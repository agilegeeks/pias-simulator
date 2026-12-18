package reports

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/profile"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// Local RaportariException codes (separate registry, docs/local-codes.md). They are
// simulator conventions, never CNAS codes.
const (
	CodeBadArchive      = 9101
	CodeBadCMS          = 9102
	CodeBadXSD          = 9103
	CodeBadName         = 9104
	CodeIdentity        = 9105
	CodeUnsupported     = 9106
	CodeFilenameConfict = 9107
	CodeLimit           = 9108
	CodeQuota           = 9109
	CodeDatesOrder      = 9201
	CodeUICDenied       = 9202
	CodeStencilDenied   = 9203
	CodeNoContract      = 9110 // M5: the provider has no contract of the requested category
)

func rf(code int, local, msg string) *soap.Fault {
	return &soap.Fault{HTTP: 500, Code: "Client", Message: msg, Local: local, Class: "soap_client",
		Raportari: &soap.Raportari{ErrorCode: code, Message: local + ": " + msg}}
}

// ReportSnapshot is the normalized, synthetic-only content stored with the job.
type ReportSnapshot struct {
	Profile    string     `json:"profile,omitempty"` // "" = MF (rows written before M5)
	AppID      string     `json:"app_id"`
	RapDate    string     `json:"rap_date"`
	StartFrom  string     `json:"start_from"`
	EndTo      string     `json:"end_to"`
	ContractNo string     `json:"contract_no"`
	Physicians []PhysSnap `json:"physicians"`
	Clin       []ClinSvc  `json:"clin,omitempty"` // CLIN: clinicServices/clinicService
	Reca       []RecaEp   `json:"reca,omitempty"` // RECA: recoveryAmbServices/recoveryAmbService
}

type PhysSnap struct {
	Stencil    string    `json:"stencil"`
	ContractNo string    `json:"contract_no"`
	FiscalCode string    `json:"fiscal_code"`
	Services   []SvcSnap `json:"services"`
	Enlisted   []EnlSnap `json:"enlisted"`
}

type SvcSnap struct {
	AppID    string `json:"app_id"`
	PID      string `json:"pid"`
	CID      string `json:"cid"`
	Code     string `json:"code"`
	Pack     string `json:"pack"`
	Date     string `json:"date"`
	Stencil  string `json:"stencil"`
	Quantity int    `json:"quantity"`
	Path     string `json:"path"`
}

type EnlSnap struct {
	AppID string   `json:"app_id"`
	PID   string   `json:"pid"`
	CID   string   `json:"cid"`
	Ops   []OpSnap `json:"ops"`
	Path  string   `json:"path"`
}

type OpSnap struct {
	AppID    string `json:"app_id"`
	MoveType string `json:"move_type"`
	Date     string `json:"date"`
	Event    string `json:"event"`
}

type Service struct {
	St    *store.Store
	Cfg   *config.Config
	Reg   *contracts.Registry
	Rules func() *rules.Set
	CA    *x509.CertPool
}

type Prepared struct {
	FileName   string
	ReportType string
	ContractID string
	XMLHash    []byte
	ZipHash    []byte
	XMLSize    int
	Snap       ReportSnapshot
}

type SendResult struct {
	ReportID  uuid.UUID
	Ack       int
	Duplicate bool // same key and same content: stored confirmation returned
	Possible  bool
}

var nameRe = regexp.MustCompile(`^(MF|CLIN|RECA)_(\d{8})_(\d{8})_(\d{4})\.xml$`)

var (
	svcUnsupportedAttrs = map[string]bool{"cardNo": true, "authorizedPersonCid": true, "signature": true, "signHash": true, "imc": true, "bloodPressure": true,
		"cardioDiseaseFamilyHistory": true, "lipidMetabolismFamilyHistory": true, "smokingStatus": true, "specialistStencilNo": true, "specialistContractNo": true,
		"specialistContractInsuranceHouse": true, "physicianSpecialty": true, "personType": true}
)

// Prepare runs every synchronous check without writing anything.
func (s *Service) Prepare(ctx context.Context, sess *auth.Session, reportType, b64 string) (*Prepared, *soap.Fault) {
	pf := profile.ByReportType(reportType)
	if pf == nil {
		return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_REPORT_TYPE", "reportType nesuportat in aceasta livrare (MF, CLIN, RECA)")
	}
	zipBytes, err := DecodeBase64(b64, s.Cfg.Limits.MaxZipDecoded)
	switch {
	case errors.Is(err, ErrTooLarge):
		return nil, rf(CodeLimit, "SIM_LIMIT_EXCEEDED", "limita de dimensiune depasita")
	case err != nil:
		return nil, rf(CodeBadArchive, "SIM_BASE64_INVALID", "continut Base64 invalid")
	}
	name, member, err := ReadSingleMember(zipBytes, s.Cfg.Limits.MaxUncompressed)
	switch {
	case errors.Is(err, ErrTooLarge):
		return nil, rf(CodeLimit, "SIM_LIMIT_EXCEEDED", "limita de dimensiune depasita")
	case err != nil:
		f := rf(CodeBadArchive, "SIM_ZIP_INVALID", "arhiva nu respecta structura permisa")
		f.Detail = err.Error()
		return nil, f
	}
	// DOC01: name, prefix, provider code and calendar validity.
	m := nameRe.FindStringSubmatch(name)
	if m == nil {
		return nil, rf(CodeBadName, "SIM_DOC_NAME_MISMATCH", "numele fisierului nu respecta formatul {prefix}_{cod}_{AAAALLZZ}_{HHMM}.xml")
	}
	if m[1] != reportType || m[2] != sess.UIC {
		return nil, rf(CodeBadName, "SIM_DOC_NAME_MISMATCH", "prefixul sau codul din numele fisierului nu corespund raportului sau furnizorului")
	}
	if _, err := time.Parse("20060102", m[3]); err != nil {
		return nil, rf(CodeBadName, "SIM_DOC_NAME_MISMATCH", "data din numele fisierului nu este calendaristica")
	}
	if hh, _ := strconv.Atoi(m[4][:2]); hh > 23 {
		return nil, rf(CodeBadName, "SIM_DOC_NAME_MISMATCH", "ora din numele fisierului este invalida")
	}
	if mm, _ := strconv.Atoi(m[4][2:]); mm > 59 {
		return nil, rf(CodeBadName, "SIM_DOC_NAME_MISMATCH", "minutul din numele fisierului este invalid")
	}
	xmlBytes, err := VerifyCMS(member, s.CA, sess.CertFP)
	if err != nil {
		f := rf(CodeBadCMS, "SIM_CMS_INVALID", "semnatura CMS nu a putut fi verificata")
		f.Detail = err.Error()
		return nil, f
	}
	root, err := xmlx.ParseBytes(xmlBytes, s.Cfg.Limits.MaxXMLDepth)
	if err != nil {
		f := rf(CodeBadXSD, "SIM_XML_REJECTED", "documentul XML a fost respins")
		f.Detail = err.Error()
		return nil, f
	}
	schema, err := s.Reg.Schema(contracts.Key{Service: "SiuiWS", Operation: "sendReport", ReportType: pf.Code, Direction: "request"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := schema.Validate(xmlBytes); err != nil {
		f := rf(CodeBadXSD, "SIM_XSD_INVALID", "documentul nu respecta "+pf.ImportSchema)
		f.Schema = schema.Name
		f.Detail = err.Error()
		return nil, f
	}
	var snap *ReportSnapshot
	var fault *soap.Fault
	switch pf.Code {
	case "CLIN":
		snap, fault = normalizeClin(root, sess)
	case "RECA":
		snap, fault = normalizeReca(root, sess)
	default:
		snap, fault = normalize(root, sess)
	}
	if fault != nil {
		return nil, fault
	}
	xh := sha256.Sum256(xmlBytes)
	zh := sha256.Sum256(zipBytes)
	return &Prepared{FileName: name, ReportType: reportType, ContractID: snap.ContractNo, XMLHash: xh[:], ZipHash: zh[:], XMLSize: len(xmlBytes), Snap: *snap}, nil
}

func normalize(root *xmlx.Node, sess *auth.Session) (*ReportSnapshot, *soap.Fault) {
	snap := &ReportSnapshot{AppID: root.A("AppID"), RapDate: root.A("rapDate"), StartFrom: root.A("startFrom"), EndTo: root.A("endTo")}
	if snap.StartFrom > snap.EndTo {
		return nil, rf(CodeBadXSD, "SIM_PERIOD_ORDER", "startFrom este dupa endTo")
	}
	for _, c := range root.Children {
		if c.Local != "physician" {
			return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta "+c.Local+" nu este suportata in aceasta livrare")
		}
		ps := PhysSnap{Stencil: c.A("stencil"), ContractNo: c.A("contractNo"), FiscalCode: c.A("fiscalCode")}
		if ps.FiscalCode != sess.UIC {
			return nil, rf(CodeIdentity, "SIM_ACCESS_DENIED", "identitatea din document nu corespunde sesiunii")
		}
		if snap.ContractNo == "" {
			snap.ContractNo = ps.ContractNo
		} else if snap.ContractNo != ps.ContractNo {
			return nil, rf(CodeBadName, "SIM_MULTIPLE_CONTRACTS", "un raport reprezinta un singur contract MF")
		}
		for _, sec := range c.Children {
			switch sec.Local {
			case "capita":
				for ei, e := range sec.Children {
					if e.Local != "enlisted" {
						return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta capita/"+e.Local+" nu este suportata")
					}
					es := EnlSnap{AppID: e.A("AppID"), PID: e.A("pid"), CID: e.A("cid"), Path: fmt.Sprintf("/report/physician[%s]/capita/enlisted[%d]", ps.Stencil, ei+1)}
					for _, ch := range e.Children {
						if ch.Local != "operations" {
							return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta enlisted/"+ch.Local+" nu este suportata")
						}
						for _, o := range ch.Children {
							for _, a := range o.Attrs {
								if a.Space == "" && (a.Local == "cardNo" || a.Local == "authorizedPersonCid" || a.Local == "signature" || a.Local == "signHash") {
									return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "atributul "+a.Local+" nu este suportat")
								}
							}
							es.Ops = append(es.Ops, OpSnap{AppID: o.A("AppID"), MoveType: o.A("moveType"), Date: o.A("date"), Event: o.A("event")})
						}
					}
					ps.Enlisted = append(ps.Enlisted, es)
				}
			case "services":
				for si, svc := range sec.Children {
					if svc.Local != "service" {
						return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta services/"+svc.Local+" nu este suportata")
					}
					if len(svc.Children) > 0 {
						return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta service/"+svc.Children[0].Local+" nu este suportata")
					}
					for _, a := range svc.Attrs {
						if a.Space == "" && svcUnsupportedAttrs[a.Local] {
							return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "atributul "+a.Local+" nu este suportat")
						}
					}
					q, _ := strconv.Atoi(svc.A("quantity"))
					ps.Services = append(ps.Services, SvcSnap{AppID: svc.A("AppID"), PID: svc.A("pid"), CID: svc.A("cid"), Code: svc.A("code"), Pack: svc.A("packCode"),
						Date: svc.A("date"), Stencil: svc.A("stencil"), Quantity: q, Path: fmt.Sprintf("/report/physician[%s]/services/service[%d]", ps.Stencil, si+1)})
				}
			default:
				return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta "+sec.Local+" nu este suportata in aceasta livrare")
			}
		}
		snap.Physicians = append(snap.Physicians, ps)
	}
	if snap.ContractNo == "" {
		return nil, rf(CodeBadXSD, "SIM_XSD_INVALID", "raportul nu contine niciun medic")
	}
	return snap, nil
}

// Commit persists the report and its single job in one transaction. beforeCommit runs
// just before COMMIT; returning an error rolls everything back (fault phase before_commit).
func (s *Service) Commit(ctx context.Context, sess *auth.Session, p *Prepared, beforeCommit func() error) (*SendResult, *soap.Fault) {
	var res *SendResult
	var fault *soap.Fault
	err := s.St.WithTx(ctx, func(tx pgx.Tx) error {
		res, fault = nil, nil
		if err := store.RequireActive(ctx, tx, sess.GenID); err != nil {
			return err
		}
		var used int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size_bytes),0) FROM artifacts WHERE generation_id=$1`, sess.GenID).Scan(&used); err != nil {
			return err
		}
		if used >= s.Cfg.Limits.ArtifactQuotaBytes {
			fault = rf(CodeQuota, "SIM_QUOTA_EXCEEDED", "cota de stocare a instantei a fost depasita")
			return nil
		}
		simNow, err := store.SimNow(ctx, tx, sess.GenID)
		if err != nil {
			return err
		}
		// Provider-isolated contract check against the generation snapshot rows.
		pf := profile.ByReportType(p.ReportType)
		var cat string
		var prov string
		if err := tx.QueryRow(ctx, `SELECT category, provider_id FROM contracts WHERE generation_id=$1 AND id=$2`, sess.GenID, p.ContractID).Scan(&cat, &prov); err != nil || prov != sess.ProviderID {
			// A provider with no contract of the requested category has no rights to the profile.
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM contracts WHERE generation_id=$1 AND provider_id=$2 AND category=$3`, sess.GenID, sess.ProviderID, pf.ContractCategory).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				fault = rf(CodeNoContract, "SIM_NO_CONTRACT_FOR_CATEGORY", "furnizorul nu are contract "+pf.ContractCategory+": fara drepturi pe acest profil")
				return nil
			}
			fault = rf(CodeIdentity, "SIM_ACCESS_DENIED", "contract necunoscut pentru furnizor")
			return nil
		}
		if cat != pf.ContractCategory {
			fault = rf(CodeIdentity, "SIM_CONTRACT_CATEGORY_MISMATCH", "contractul nu apartine categoriei "+pf.ContractCategory)
			return nil
		}
		ver, err := s.St.DataVersion(ctx, sess.GenID)
		if err != nil {
			return err
		}
		cat2, err := siui.LatestPublished(ctx, tx, sess.GenID, pf.CatalogueStore, simNow)
		if err != nil {
			return err
		}
		var catID *int
		if cat2 != nil {
			catID = &cat2.ID
		}
		// Only synthetic identifiers may be persisted.
		allowed, err := identifiersAllowed(ctx, tx, sess.GenID, &p.Snap)
		if err != nil {
			return err
		}
		if !allowed {
			fault = rf(CodeIdentity, "SIM_IDENTIFIER_NOT_ALLOWED", "identificatori in afara setului sintetic permis")
			return nil
		}
		snapJSON, _ := json.Marshal(p.Snap)
		ack := s.Cfg.AckReceived
		id := uuid.New()
		ct, err := tx.Exec(ctx, `INSERT INTO reports (id,generation_id,provider_id,file_name,report_type,contract_id,app_id,xml_sha256,zip_sha256,xml_size,period_from,period_to,snapshot,ref_version,catalogue_version,rule_version,ack_value,received_sim)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
			ON CONFLICT (generation_id, provider_id, file_name) DO NOTHING`,
			id, sess.GenID, sess.ProviderID, p.FileName, p.ReportType, p.ContractID, p.Snap.AppID, p.XMLHash, p.ZipHash, p.XMLSize, p.Snap.StartFrom, p.Snap.EndTo, snapJSON, ver, catID, s.Rules().Version, ack, simNow)
		if err != nil {
			return err
		}
		if ct.RowsAffected() == 0 {
			var xh []byte
			var rt, cid string
			var ackStored int
			var rid uuid.UUID
			if err := tx.QueryRow(ctx, `SELECT id, xml_sha256, report_type, contract_id, ack_value FROM reports WHERE generation_id=$1 AND provider_id=$2 AND file_name=$3`, sess.GenID, sess.ProviderID, p.FileName).Scan(&rid, &xh, &rt, &cid, &ackStored); err != nil {
				return err
			}
			if string(xh) == string(p.XMLHash) && rt == p.ReportType && cid == p.ContractID {
				res = &SendResult{ReportID: rid, Ack: ackStored, Duplicate: true}
				return nil // nothing to write: no second job
			}
			fault = rf(CodeFilenameConfict, "SIM_FILENAME_CONFLICT", "numele fisierului este deja folosit pentru alt continut")
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO report_jobs (report_id,generation_id,status,due_at) VALUES ($1,$2,'queued',$3)`, id, sess.GenID, simNow.Add(s.Cfg.ReportDelay)); err != nil {
			return err
		}
		var dup bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reports WHERE generation_id=$1 AND provider_id=$2 AND xml_sha256=$3 AND id<>$4)`, sess.GenID, sess.ProviderID, p.XMLHash, id).Scan(&dup); err != nil {
			return err
		}
		if dup {
			if _, err := tx.Exec(ctx, `UPDATE reports SET possible_duplicate=true WHERE id=$1`, id); err != nil {
				return err
			}
			if err := store.Audit(ctx, tx, sess.GenID, "", sess.PrincipalID, "report.possible_duplicate", map[string]any{"report_id": id.String()}, &simNow); err != nil {
				return err
			}
		}
		if err := store.Audit(ctx, tx, sess.GenID, "", sess.PrincipalID, "report.received", map[string]any{"report_id": id.String(), "provider": sess.ProviderID}, &simNow); err != nil {
			return err
		}
		if beforeCommit != nil {
			if err := beforeCommit(); err != nil {
				return err
			}
		}
		res = &SendResult{ReportID: id, Ack: ack, Possible: dup}
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrGenerationChanged) {
			return nil, soap.ClientFault("SIM_GENERATION_CHANGED", "setul de date a fost resetat; reautentifica-te")
		}
		if errors.Is(err, ErrAbort) {
			return nil, &soap.Fault{HTTP: 0, Code: "Server", Local: "SIM_FAULT_ABORT", Message: "abort", Class: "fault_injected"}
		}
		return nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	if fault != nil {
		return nil, fault
	}
	return res, nil
}

// ErrAbort is returned by beforeCommit to roll back and abort the transport.
var ErrAbort = errors.New("abort injectat inainte de commit")

func identifiersAllowed(ctx context.Context, tx pgx.Tx, gen int64, snap *ReportSnapshot) (bool, error) {
	for _, r := range snap.IDRefs() {
		pid, cid := r[0], r[1]
		if pid == "" && cid == "" {
			return false, nil
		}
		if pid == "0000000000099" || cid == "00000000000000000099" {
			continue // reserved P99 key (non-existent case)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM persons WHERE generation_id=$1 AND ((pid IS NOT NULL AND pid=NULLIF($2,'')) OR (cid IS NOT NULL AND cid=NULLIF($3,'')))`, gen, pid, cid).Scan(&n); err != nil {
			return false, err
		}
		if n == 0 {
			return false, nil
		}
	}
	return true, nil
}

// IDRefs lists every (pid, cid) pair of the report, whatever its profile.
func (s *ReportSnapshot) IDRefs() [][2]string {
	var out [][2]string
	for _, ph := range s.Physicians {
		for _, sv := range ph.Services {
			out = append(out, [2]string{sv.PID, sv.CID})
		}
		for _, e := range ph.Enlisted {
			out = append(out, [2]string{e.PID, e.CID})
		}
	}
	for _, c := range s.Clin {
		out = append(out, [2]string{c.PID, c.CID})
	}
	for _, e := range s.Reca {
		out = append(out, [2]string{e.PID, e.CID})
	}
	return out
}
