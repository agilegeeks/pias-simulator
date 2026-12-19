package rules

import (
	"regexp"
	"strconv"

	"github.com/agilegeeks/pias-simulator/internal/refdata"
)

// M6 (SIPE) evaluators. The prescription and its drugs are rules.Items of kind "rx" and
// "rxdrug"; everything an evaluator needs from the registry (the state of the number) is
// preloaded in Request.RxNumbers by the caller, so the engine stays pure and read-only.

// RxItem carries the prescription-specific facts of an Item.
type RxItem struct {
	Series, No     string
	Sex, Birth     string // as reported (optional in the validation request)
	Pos            string // drug position
	Substance      string
	ReportedOnline string // "0" offline / "1" online, "" when not reported
}

// RxNumber is the registry state of one allocated number as seen by the caller.
type RxNumber struct {
	State     string // allocated | prescribed | cancelled | dispensed_fixture
	Owned     bool   // the number belongs to the calling provider
	Online    bool   // the series was allocated for the online mode
	ValidFrom string // first valid day of the series
}

var synthDrugRe = regexp.MustCompile(`^SYN[A-Z0-9]{1,16}$`)
var synthSubstanceRe = regexp.MustCompile(`^SYN[A-Za-z0-9 ._-]{0,100}$`)

// RxKey builds the lookup key of Request.RxNumbers.
func RxKey(series, no string) string { return series + "/" + no }

func evalRxNumber(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rx" || it.Rx == nil {
		return nil
	}
	n, ok := rq.RxNumbers[RxKey(it.Rx.Series, it.Rx.No)]
	if !ok || !n.Owned {
		return []hit{{}} // unknown number and somebody else's number look the same: no disclosure
	}
	switch n.State {
	case "allocated":
		return nil
	case "cancelled":
		return []hit{{variant: "cancelled"}}
	}
	return []hit{{variant: "used"}}
}

func evalRxContractPhysician(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rx" {
		return nil
	}
	exists, active := snap.ContractActive(rq.ProviderID, rq.ContractNo, it.Date)
	if !exists || !active {
		return []hit{{variant: "contract"}}
	}
	if !snap.PhysicianActive(rq.ContractNo, it.Stencil, it.Date) {
		return []hit{{}}
	}
	return nil
}

func evalRxPatient(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rx" {
		return nil
	}
	p := snap.PersonFor(it.PID, it.CID)
	if p == nil {
		return []hit{{variant: "unknown"}}
	}
	if p.InsuranceState(it.Date) != 1 {
		return []hit{{}}
	}
	return nil
}

func evalRxPatientData(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rx" || it.Rx == nil {
		return nil
	}
	p := snap.PersonFor(it.PID, it.CID)
	if p == nil {
		return nil // reported by the patient rule
	}
	if (it.Rx.Sex != "" && it.Rx.Sex != strconv.Itoa(p.Gender)) || (it.Rx.Birth != "" && it.Rx.Birth != p.Birth) {
		return []hit{{}}
	}
	return nil
}

func evalRxDate(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rx" || it.Rx == nil {
		return nil
	}
	if rq.Today != "" && it.Date > rq.Today {
		return []hit{{}}
	}
	if n, ok := rq.RxNumbers[RxKey(it.Rx.Series, it.Rx.No)]; ok && n.Owned && n.ValidFrom != "" && it.Date < n.ValidFrom {
		return []hit{{variant: "series"}}
	}
	return nil
}

func evalRxDrug(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rxdrug" || it.Rx == nil {
		return nil
	}
	if it.Code != "" && !synthDrugRe.MatchString(it.Code) {
		return []hit{{}}
	}
	if it.Rx.Substance != "" && !synthSubstanceRe.MatchString(it.Rx.Substance) {
		return []hit{{}}
	}
	return nil
}

func evalRxPos(rq *Request, it *Item, idx int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rxdrug" || it.Rx == nil || it.Rx.Pos == "" {
		return nil
	}
	for i := 0; i < idx; i++ {
		o := &rq.Items[i]
		if o.Kind == "rxdrug" && o.Rx != nil && o.ParentAppID == it.ParentAppID && o.Rx.Pos == it.Rx.Pos {
			return []hit{{}}
		}
	}
	return nil
}

func evalRxMode(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "rx" || it.Rx == nil || it.Rx.ReportedOnline == "" {
		return nil
	}
	n, ok := rq.RxNumbers[RxKey(it.Rx.Series, it.Rx.No)]
	if !ok || !n.Owned {
		return nil
	}
	if n.Online != (it.Rx.ReportedOnline == "1") {
		return []hit{{}}
	}
	return nil
}

func init() {
	evaluators["rx_number_allocated"] = evalRxNumber
	evaluators["rx_contract_physician"] = evalRxContractPhysician
	evaluators["rx_patient_insured"] = evalRxPatient
	evaluators["rx_patient_data"] = evalRxPatientData
	evaluators["rx_date_valid"] = evalRxDate
	evaluators["rx_drug_synthetic"] = evalRxDrug
	evaluators["rx_pos_unique"] = evalRxPos
	evaluators["rx_mode_consistent"] = evalRxMode
	evaluators["sipe_module"] = func(*Request, *Item, int, *refdata.Snapshot, *Rule) []hit { return nil }
	validScopes["RX_PREVALIDATION"] = true
	validScopes["RX_PROCESS"] = true
}

// Make builds a finding for a rule applied outside the generic loop (for example after a
// lost race on a number). The second result is false when the rule is absent or disabled.
func (s *Set) Make(id, variant string, idx int, path, appID string) (Finding, bool) {
	r := s.byID[id]
	if r == nil || !r.Enabled {
		return Finding{}, false
	}
	code, msg := r.LocalCode, r.Message
	if v, ok := r.Variants[variant]; ok && variant != "" {
		code, msg = v.LocalCode, v.Message
	}
	return Finding{RuleID: r.ID, Severity: r.Severity, Source: r.Source, SourceRef: r.SourceRef, EntityPath: path, AppID: appID, LocalCode: code, Message: msg, ItemIndex: idx}, true
}
