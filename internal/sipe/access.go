package sipe

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

// PharmacyCategory is the contract category of the fictional pharmacy of the scenarios.
const PharmacyCategory = "FRM"

// Ref identifies one prescription the way getPrescribedPrescription and
// cancelPrescribedPrescription do: issuer, contract, series, number and date.
type Ref struct {
	ProviderCode, Stencil, ContractNo, ContractType, House string
	Series, No, Date                                       string // Date: civil day
}

var workPlaceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,20}$`)

func (s *Service) audit(ctx context.Context, sess *auth.Session, trace, op, reason string, now time.Time) {
	_ = store.Audit(ctx, s.St.Pool, sess.GenID, trace, sess.PrincipalID, "access.denied", map[string]any{"operation": op, "reason": reason}, &now)
}

// Get implements EPrescriptionWS.getPrescribedPrescription for the fictional pharmacy: a
// prescription is visible only through an explicit share, and a single refusal answers
// every mismatch (unknown number, other issuer, wrong date, not shared).
func (s *Service) Get(ctx context.Context, sess *auth.Session, trace string, r Ref, now time.Time) (*Outcome, *soap.Fault) {
	series, no := strings.ToUpper(r.Series), Number(r.No)
	if no < 1 || !seriesRe.MatchString(r.Series) || r.ContractType != PrescriberCategory {
		s.audit(ctx, sess, trace, "getPrescribedPrescription", "shape", now)
		return nil, FaultAccess()
	}
	var raw []byte
	var state string
	var ref int64
	var who Party
	err := s.St.Pool.QueryRow(ctx, `SELECT p.state, p.ref_id, p.doc, pr.uic, pr.name, pr.insurance_house
		FROM prescriptions p
		JOIN providers pr ON pr.generation_id=p.generation_id AND pr.id=p.provider_id
		JOIN rx_shares sh ON sh.generation_id=p.generation_id AND sh.prescription_id=p.id AND sh.pharmacy_provider_id=$2
		WHERE p.generation_id=$1 AND p.series=$3 AND p.no=$4 AND p.stencil=$5 AND p.contract_no=$6 AND p.prescription_date=$7::date AND pr.uic=$8 AND pr.insurance_house=$9`,
		sess.GenID, sess.ProviderID, series, no, r.Stencil, r.ContractNo, r.Date, r.ProviderCode, r.House).Scan(&state, &ref, &raw, &who.UIC, &who.Name, &who.House)
	if errors.Is(err, pgx.ErrNoRows) {
		s.audit(ctx, sess, trace, "getPrescribedPrescription", "not-shared-or-mismatch", now)
		return nil, FaultAccess()
	}
	if err != nil {
		return nil, internal(err)
	}
	var doc Doc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, internal(err)
	}
	_, _ = s.St.Pool.Exec(ctx, `INSERT INTO rx_events (generation_id,series,no,kind,actor,trace_id,at_sim) VALUES ($1,$2,$3,'read',$4,$5,$6)`, sess.GenID, series, no, sess.PrincipalID, trace, now)
	body := RenderResponse(&doc, who, nil, ResponseState{RefID: ref, Cancelled: state == "cancelled", Dispensed: state == "dispensed_fixture"})
	schema, err := s.Reg.Schema(contracts.Key{Service: "EPrescriptionWS", Operation: "getPrescribedPrescription", Direction: "response"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := schema.Validate(body); err != nil {
		f := soap.ServerFault("SIM_OWN_RESPONSE_INVALID", "eroare interna la generarea raspunsului")
		f.Detail, f.Schema = err.Error(), schema.Name
		return nil, f
	}
	return &Outcome{Body: body, Schema: schema.Name}, nil
}

// Cancel implements EPrescriptionWS.cancelPrescribedPrescription for the issuer: only a
// prescription in state prescribed can be cancelled, once, with a reason and an audit event.
func (s *Service) Cancel(ctx context.Context, sess *auth.Session, trace string, r Ref, reason string, now time.Time) *soap.Fault {
	if r.ProviderCode != sess.UIC {
		s.audit(ctx, sess, trace, "cancelPrescribedPrescription", "uic", now)
		return FaultAccess()
	}
	if r.ContractType != PrescriberCategory {
		return Fault(CodeUnsupAttr, "SIM_UNSUPPORTED_REPORT_TYPE", "contractType nesuportat: "+PrescriberCategory)
	}
	if !reasonRe.MatchString(reason) {
		return Fault(CodeUnsupAttr, "SIM_VALUE_NOT_ALLOWED", "motivul anularii: 1-200 caractere dintre litere, cifre si ._,/- (fara date personale)")
	}
	series, no := strings.ToUpper(r.Series), Number(r.No)
	if no < 1 || !seriesRe.MatchString(r.Series) {
		return Fault(CodeNotFound, "SIM_RX_NOT_FOUND", "reteta nu a fost gasita pentru acest emitent")
	}
	var fault *soap.Fault
	err := s.St.WithTx(ctx, func(tx pgx.Tx) error {
		fault = nil
		if err := store.RequireActive(ctx, tx, sess.GenID); err != nil {
			return err
		}
		var id uuid.UUID
		var state string
		err := tx.QueryRow(ctx, `SELECT p.id, p.state FROM prescriptions p JOIN providers pr ON pr.generation_id=p.generation_id AND pr.id=p.provider_id
			WHERE p.generation_id=$1 AND p.provider_id=$2 AND p.series=$3 AND p.no=$4 AND p.stencil=$5 AND p.contract_no=$6 AND p.prescription_date=$7::date AND pr.insurance_house=$8 FOR UPDATE OF p`,
			sess.GenID, sess.ProviderID, series, no, r.Stencil, r.ContractNo, r.Date, r.House).Scan(&id, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			fault = Fault(CodeNotFound, "SIM_RX_NOT_FOUND", "reteta nu a fost gasita pentru acest emitent")
			return nil
		}
		if err != nil {
			return err
		}
		switch state {
		case "cancelled":
			fault = Fault(CodeNotCancel, "SIM_RX_ALREADY_CANCELLED", "reteta este deja anulata")
			return nil
		case "dispensed_fixture":
			fault = Fault(CodeNotCancel, "SIM_RX_DISPENSED", "reteta este marcata ca eliberata: anularea este refuzata")
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE prescriptions SET state='cancelled', cancel_reason=$2, version=version+1, updated_sim=$3 WHERE id=$1 AND state='prescribed'`, id, reason, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE rx_numbers SET state='cancelled', version=version+1 WHERE generation_id=$1 AND series=$2 AND no=$3`, sess.GenID, series, no); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO rx_events (generation_id,series,no,prescription_id,kind,from_state,to_state,actor,reason,trace_id,at_sim) VALUES ($1,$2,$3,$4,'cancel','prescribed','cancelled',$5,$6,$7,$8)`,
			sess.GenID, series, no, id, sess.PrincipalID, reason, trace, now)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrGenerationChanged) {
			return soap.ClientFault("SIM_GENERATION_CHANGED", "setul de date a fost resetat; reautentifica-te")
		}
		return internal(err)
	}
	if fault != nil && fault.Raportari != nil && fault.Raportari.ErrorCode == CodeNotCancel {
		// the refusal is part of the audit trail: it changes no state
		_, _ = s.St.Pool.Exec(ctx, `INSERT INTO rx_events (generation_id,series,no,kind,actor,reason,trace_id,at_sim) VALUES ($1,$2,$3,'cancel_refused',$4,$5,$6,$7)`,
			sess.GenID, series, no, sess.PrincipalID, fault.Local, trace, now)
	}
	return fault
}

// StatusReq are the parameters of getStatusForPrescriptions.
type StatusReq struct {
	House, ProviderCode, ContractNo, ContractType, From, To, WorkPlace string
}

// Status implements EPrescriptionWS.getStatusForPrescriptions: the report of the
// prescriptions shared with the calling pharmacy in the interval.
func (s *Service) Status(ctx context.Context, sess *auth.Session, trace string, q StatusReq, now time.Time) (*Outcome, *soap.Fault) {
	if q.ProviderCode != sess.UIC || q.ContractType != PharmacyCategory || !workPlaceRe.MatchString(q.WorkPlace) {
		s.audit(ctx, sess, trace, "getStatusForPrescriptions", "identity", now)
		return nil, FaultAccess()
	}
	who, err := s.party(ctx, sess.GenID, sess.ProviderID)
	if err != nil {
		return nil, internal(err)
	}
	var n int
	if err := s.St.Pool.QueryRow(ctx, `SELECT count(*) FROM contracts WHERE generation_id=$1 AND provider_id=$2 AND id=$3 AND category=$4`, sess.GenID, sess.ProviderID, q.ContractNo, PharmacyCategory).Scan(&n); err != nil {
		return nil, internal(err)
	}
	if n == 0 || q.House != who.House {
		s.audit(ctx, sess, trace, "getStatusForPrescriptions", "contract", now)
		return nil, FaultAccess()
	}
	if q.To < q.From {
		return nil, Fault(CodeDates, "SIM_DATES_ORDER", "startFrom trebuie sa fie anterior sau egal cu endTo")
	}
	rows, err := s.St.Pool.Query(ctx, `SELECT p.series, p.no, p.ref_id, p.state FROM prescriptions p
		JOIN rx_shares sh ON sh.generation_id=p.generation_id AND sh.prescription_id=p.id AND sh.pharmacy_provider_id=$2
		WHERE p.generation_id=$1 AND p.prescription_date BETWEEN $3::date AND $4::date ORDER BY p.prescription_date, p.series, p.no`, sess.GenID, sess.ProviderID, q.From, q.To)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var list []StatusRow
	for rows.Next() {
		var r StatusRow
		if err := rows.Scan(&r.Series, &r.No, &r.RefID, &r.State); err != nil {
			return nil, internal(err)
		}
		r.IssuedType = "0"
		if r.State == "dispensed_fixture" {
			r.IssuedType = "1"
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, internal(err)
	}
	if len(list) == 0 {
		// getStatusForPrescriptionsResponse.xsd requires at least one <prescriptions>: no document
		// can express "nothing", and a fake empty success is never produced (D14).
		return nil, Fault(CodeNoResult, "SIM_RX_NO_RESULT", "nicio reteta partajata cu aceasta farmacie in interval (schema nu poate reprezenta lista goala)")
	}
	body := StatusXML(who, q.ContractNo, q.ContractType, q.House, q.From, q.To, q.WorkPlace, list)
	schema, err := s.Reg.Schema(contracts.Key{Service: "EPrescriptionWS", Operation: "getStatusForPrescriptions", Direction: "response"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := schema.Validate(body); err != nil {
		f := soap.ServerFault("SIM_OWN_RESPONSE_INVALID", "eroare interna la generarea raspunsului")
		f.Detail, f.Schema = err.Error(), schema.Name
		return nil, f
	}
	return &Outcome{Body: body, Schema: schema.Name}, nil
}

// Sentinel errors of Share, mapped by the administrative API.
var (
	ErrNoPrescription = errors.New("reteta nu exista in generatia activa")
	ErrNotPharmacy    = errors.New("furnizorul nu are contract de farmacie (" + PharmacyCategory + ")")
)

type execQuery interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Share relates a prescription to a pharmacy provider; nothing else gives a pharmacy
// access. Idempotent. The pharmacy must hold a contract of PharmacyCategory.
func Share(ctx context.Context, q execQuery, gen int64, id uuid.UUID, pharmacy string, now time.Time) error {
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM prescriptions WHERE generation_id=$1 AND id=$2`, gen, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNoPrescription
	}
	if err := q.QueryRow(ctx, `SELECT count(*) FROM contracts WHERE generation_id=$1 AND provider_id=$2 AND category=$3`, gen, pharmacy, PharmacyCategory).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotPharmacy
	}
	_, err := q.Exec(ctx, `INSERT INTO rx_shares (generation_id,prescription_id,pharmacy_provider_id,created_sim) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, gen, id, pharmacy, now)
	return err
}
