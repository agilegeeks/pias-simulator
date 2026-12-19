package sipe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// Outcome is the structured result of a process call (besides the XML), for the request log.
type Outcome struct {
	Body       []byte
	Findings   []rules.Finding
	Prescribed bool
	Replay     bool
	Schema     string
}

// Party reads the registry identity of a provider (never taken from request text).
func (s *Service) Party(ctx context.Context, gen int64, provider string) (Party, error) {
	return s.party(ctx, gen, provider)
}

func (s *Service) party(ctx context.Context, gen int64, provider string) (Party, error) {
	var p Party
	err := s.St.Pool.QueryRow(ctx, `SELECT uic, name, insurance_house FROM providers WHERE generation_id=$1 AND id=$2`, gen, provider).Scan(&p.UIC, &p.Name, &p.House)
	return p, err
}

func (s *Service) snapshot(ctx context.Context, gen int64) (*refdata.Snapshot, error) {
	ver, err := s.St.DataVersion(ctx, gen)
	if err != nil {
		return nil, err
	}
	return refdata.Load(ctx, s.St.Pool, gen, ver, 0)
}

type numberRow struct {
	rules.RxNumber
	Hash  []byte
	RefID int64
}

// loadNumber reads the registry state of one number, as seen by provider.
func loadNumber(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, gen int64, provider, series string, no int64) (numberRow, bool, error) {
	var r numberRow
	var owner string
	err := q.QueryRow(ctx, `SELECT n.state, n.provider_id, s.is_online, s.valid_from::text, COALESCE(p.content_hash, ''::bytea), COALESCE(p.ref_id, 0)
		FROM rx_numbers n JOIN rx_series s ON s.id=n.series_id
		LEFT JOIN prescriptions p ON p.generation_id=n.generation_id AND p.series=n.series AND p.no=n.no
		WHERE n.generation_id=$1 AND n.series=$2 AND n.no=$3`, gen, series, no).Scan(&r.State, &owner, &r.Online, &r.ValidFrom, &r.Hash, &r.RefID)
	if errors.Is(err, pgx.ErrNoRows) {
		return numberRow{}, false, nil
	}
	if err != nil {
		return numberRow{}, false, err
	}
	r.Owned = owner == provider
	return r, true, nil
}

func isErr(fs []rules.Finding) bool {
	for _, f := range fs {
		if f.Severity != "warning" {
			return true
		}
	}
	return false
}

func internal(err error) *soap.Fault {
	f := soap.ServerFault("SIM_INTERNAL", "eroare interna neasteptata")
	f.Class = "internal"
	f.Detail = err.Error()
	return f
}

// Process implements EPrescriptionWS.processPrescribedPrescription: it validates the
// prescription and, when no error-level finding remains, moves the number from allocated
// to prescribed exactly once. A prescription with errors leaves the registry unchanged.
func (s *Service) Process(ctx context.Context, sess *auth.Session, trace, xmlText string, now time.Time) (*Outcome, *soap.Fault) {
	if int64(len(xmlText)) > s.Cfg.Limits.MaxZipDecoded {
		return nil, Fault(CodeXML, "SIM_PAYLOAD_TOO_LARGE", "document prea mare")
	}
	root, err := xmlx.ParseBytes([]byte(xmlText), s.Cfg.Limits.MaxXMLDepth)
	if err != nil {
		f := Fault(CodeXML, "SIM_XML_REJECTED", "documentul XML a fost respins")
		f.Detail = err.Error()
		return nil, f
	}
	reqSchema, err := s.Reg.Schema(contracts.Key{Service: "EPrescriptionWS", Operation: "processPrescribedPrescription", Direction: "request"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := reqSchema.Validate([]byte(xmlText)); err != nil {
		f := Fault(CodeXML, "SIM_XSD_INVALID", "documentul nu respecta PhysicianDrugPERequest.xsd")
		f.Schema, f.Detail = reqSchema.Name, err.Error()
		return nil, f
	}
	doc, fault := ParseRequest(root)
	if fault != nil {
		return nil, fault
	}
	if doc.Req["providerCode"] != sess.UIC || doc.Rx["physicianUIC"] != sess.UIC || doc.Rx["physicianContract"] != doc.Req["contractNo"] {
		return nil, FaultAccess()
	}
	if doc.Req["contractType"] != PrescriberCategory || (doc.Rx["physicianContractType"] != "" && doc.Rx["physicianContractType"] != PrescriberCategory) {
		return nil, Fault(CodeUnsupAttr, "SIM_UNSUPPORTED_REPORT_TYPE", "contractType nesuportat: prescrierea este livrata doar pentru contracte "+PrescriberCategory)
	}
	who, err := s.party(ctx, sess.GenID, sess.ProviderID)
	if err != nil {
		return nil, internal(err)
	}
	snap, err := s.snapshot(ctx, sess.GenID)
	if err != nil {
		return nil, internal(err)
	}
	if c := snap.Contracts[doc.Req["contractNo"]]; c == nil || c.Provider != sess.ProviderID || c.Category != PrescriberCategory {
		f := Fault(CodeNoContract, "SIM_NO_CONTRACT_FOR_CATEGORY", "furnizorul nu are acest contract "+PrescriberCategory)
		f.Class = "access"
		return nil, f
	}
	series, no := strings.ToUpper(doc.Rx["series"]), Number(doc.Rx["no"])
	cur, found, err := loadNumber(ctx, s.St.Pool, sess.GenID, sess.ProviderID, series, no)
	if err != nil {
		return nil, internal(err)
	}
	// An identical resubmission of an already prescribed number is answered again from the
	// registry and changes nothing: the transition happens once.
	if found && cur.Owned && cur.State == "prescribed" && bytes.Equal(cur.Hash, doc.Hash()) {
		return s.finish(doc, who, nil, ResponseState{RefID: cur.RefID}, true, false)
	}
	rq := &rules.Request{Scope: "RX_PROCESS", ProviderID: sess.ProviderID, UIC: sess.UIC, ContractNo: doc.Req["contractNo"], ReportDate: doc.Req["reportDate"],
		Items: Items(doc, ""), RxNumbers: map[string]rules.RxNumber{}, Today: now.In(s.Cfg.Location).Format("2006-01-02")}
	if found {
		rq.RxNumbers[rules.RxKey(series, fmt.Sprint(no))] = cur.RxNumber
	}
	rs := s.Rules()
	fs := rs.Evaluate(rq, snap)
	if isErr(fs) {
		return s.finish(doc, who, fs, ResponseState{}, false, false)
	}
	var out *Outcome
	var tfault *soap.Fault
	lost := false
	err = s.St.WithTx(ctx, func(tx pgx.Tx) error {
		out, tfault, lost = nil, nil, false
		if err := store.RequireActive(ctx, tx, sess.GenID); err != nil {
			return err
		}
		ct, err := tx.Exec(ctx, `UPDATE rx_numbers SET state='prescribed', version=version+1 WHERE generation_id=$1 AND series=$2 AND no=$3 AND provider_id=$4 AND state='allocated'`,
			sess.GenID, series, no, sess.ProviderID)
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 { // another call won the number between the read and the update
			lost = true
			return nil
		}
		id := uuid.New()
		var ref int64
		if err := tx.QueryRow(ctx, `SELECT nextval('rx_ref_seq')`).Scan(&ref); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO prescriptions (id,generation_id,provider_id,series,no,stencil,contract_no,prescription_date,state,ref_id,doc,content_hash,created_sim,updated_sim)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8::date,'prescribed',$9,$10,$11,$12,$12)`,
			id, sess.GenID, sess.ProviderID, series, no, doc.Rx["physicianStencilNo"], doc.Req["contractNo"], doc.Rx["prescriptionDate"], ref, doc, doc.Hash(), now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE rx_numbers SET prescription_id=$4 WHERE generation_id=$1 AND series=$2 AND no=$3`, sess.GenID, series, no, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO rx_events (generation_id,series,no,prescription_id,kind,from_state,to_state,actor,trace_id,at_sim) VALUES ($1,$2,$3,$4,'prescribe','allocated','prescribed',$5,$6,$7)`,
			sess.GenID, series, no, id, sess.PrincipalID, trace, now); err != nil {
			return err
		}
		o, f := s.finish(doc, who, fs, ResponseState{RefID: ref}, false, true)
		if f != nil {
			tfault = f
			return errRollback
		}
		out = o
		return nil
	})
	if errors.Is(err, errRollback) {
		return nil, tfault
	}
	if err != nil {
		if errors.Is(err, store.ErrGenerationChanged) {
			return nil, soap.ClientFault("SIM_GENERATION_CHANGED", "setul de date a fost resetat; reautentifica-te")
		}
		return nil, internal(err)
	}
	if !lost {
		return out, nil
	}
	// Lost race: report why, against the state that is now committed.
	cur, found, err = loadNumber(ctx, s.St.Pool, sess.GenID, sess.ProviderID, series, no)
	if err != nil {
		return nil, internal(err)
	}
	if found && cur.Owned && cur.State == "prescribed" && bytes.Equal(cur.Hash, doc.Hash()) {
		return s.finish(doc, who, nil, ResponseState{RefID: cur.RefID}, true, false)
	}
	variant := "used"
	if found && cur.Owned && cur.State == "cancelled" {
		variant = "cancelled"
	}
	if !found || !cur.Owned {
		variant = ""
	}
	if f, ok := rs.Make("RX01", variant, 0, "/request/prescription", doc.Rx["AppID"]); ok {
		fs = append(fs, f)
	}
	return s.finish(doc, who, fs, ResponseState{}, false, false)
}

var errRollback = errors.New("rollback")

// finish renders and self-validates the response.
func (s *Service) finish(doc *Doc, who Party, fs []rules.Finding, st ResponseState, replay, prescribed bool) (*Outcome, *soap.Fault) {
	body := RenderResponse(doc, who, fs, st)
	schema, err := s.Reg.Schema(contracts.Key{Service: "EPrescriptionWS", Operation: "processPrescribedPrescription", Direction: "response"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := schema.Validate(body); err != nil {
		f := soap.ServerFault("SIM_OWN_RESPONSE_INVALID", "eroare interna la generarea raspunsului")
		f.Detail, f.Schema = err.Error(), schema.Name
		return nil, f
	}
	return &Outcome{Body: body, Findings: fs, Prescribed: prescribed || (replay && st.RefID > 0), Replay: replay, Schema: schema.Name}, nil
}
