// Package rxdata holds the SIPE data model that has no policy in it: number helpers, the
// normalized prescription document, the transactional allocation of number blocks and the
// preloaded scenario data. It imports no rule or schema code so that the scenario seeder
// can use it.
package rxdata

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PrescriberCategory is the only contract category that prescribes in this delivery: the
// PE schemas limit contractType to three characters and the scenarios use MF physicians.
const PrescriberCategory = "MF"

var digitsRe = regexp.MustCompile(`^[0-9]{1,20}$`)

// Number parses the digits of a prescription number into its canonical integer; -1 when
// it cannot name an allocated number (not digits, too long, zero).
func Number(s string) int64 {
	if !digitsRe.MatchString(s) {
		return -1
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 || n > 9_999_999_999 {
		return -1
	}
	return n
}

// Pad renders a number the way the series export does: ten digits.
func Pad(n int64) string { return strconv.FormatInt(n+10_000_000_000, 10)[1:] }

// Doc is the normalized, allow-listed content of a prescription. It is the only form in
// which a prescription is stored: the raw document is never persisted, and only values
// that match the patterns of the parser can be part of it.
type Doc struct {
	Req   map[string]string   `json:"req"`
	Rx    map[string]string   `json:"rx"`
	Drugs []map[string]string `json:"drugs"`
}

// Hash is stable: encoding/json writes map keys sorted.
func (d *Doc) Hash() []byte {
	b, _ := json.Marshal(d)
	h := sha256.Sum256(b)
	return h[:]
}

// Alloc is one allocation request (SiuiWS.generatePrescriptionSeries).
type Alloc struct {
	Gen                                  int64
	Provider, Category, OrgUnit, SubUnit string
	Online                               bool
	Quantity                             int
	ValidFrom                            string // civil date
}

// SeriesRow is one allocated interval.
type SeriesRow struct {
	ID          int64
	Series      string
	First, Last int64
	ValidFrom   string
	Generated   string // civil date
	OrgUnit     string
	SubUnit     string
	Online      bool
}

// seriesName gives the n-th series: SIM + three letters. Series are six alphabetic
// characters (S1 cap. 3.5.4).
func seriesName(n int) string {
	return "SIM" + string([]byte{byte('A' + n/676%26), byte('A' + n/26%26), byte('A' + n%26)})
}

// Allocate carves a block of numbers out of the number space of the series that belongs to
// (provider, category, sub unit, mode). Allocation is serialized per generation by an
// advisory lock, and an exclusion constraint makes an overlap impossible even if this
// code were wrong. The caller owns the transaction.
func Allocate(ctx context.Context, tx pgx.Tx, a Alloc, now time.Time, loc *time.Location) (SeriesRow, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727100, $1::int)`, a.Gen); err != nil {
		return SeriesRow{}, err
	}
	var series string
	err := tx.QueryRow(ctx, `SELECT series FROM rx_series WHERE generation_id=$1 AND provider_id=$2 AND category_code=$3 AND sub_unit_code=$4 AND is_online=$5 ORDER BY id LIMIT 1`,
		a.Gen, a.Provider, a.Category, a.SubUnit, a.Online).Scan(&series)
	if err == pgx.ErrNoRows {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT series) FROM rx_series WHERE generation_id=$1`, a.Gen).Scan(&n); err != nil {
			return SeriesRow{}, err
		}
		if n >= 26*26*26 {
			return SeriesRow{}, ErrExhausted
		}
		series = seriesName(n)
	} else if err != nil {
		return SeriesRow{}, err
	}
	var last int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(last_no),0) FROM rx_series WHERE generation_id=$1 AND series=$2`, a.Gen, series).Scan(&last); err != nil {
		return SeriesRow{}, err
	}
	first, end := last+1, last+int64(a.Quantity)
	if end > 9_999_999_999 {
		return SeriesRow{}, ErrExhausted
	}
	row := SeriesRow{Series: series, First: first, Last: end, ValidFrom: a.ValidFrom, Generated: now.In(loc).Format("2006-01-02"), OrgUnit: a.OrgUnit, SubUnit: a.SubUnit, Online: a.Online}
	if err := tx.QueryRow(ctx, `INSERT INTO rx_series (generation_id,provider_id,category_code,org_unit_code,sub_unit_code,is_online,series,first_no,last_no,valid_from,generated_sim)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`, a.Gen, a.Provider, a.Category, a.OrgUnit, a.SubUnit, a.Online, series, first, end, a.ValidFrom, now).Scan(&row.ID); err != nil {
		return SeriesRow{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO rx_numbers (generation_id,series,no,series_id,provider_id,state) SELECT $1,$2,g,$3,$4,'allocated' FROM generate_series($5::bigint,$6::bigint) g`,
		a.Gen, series, row.ID, a.Provider, first, end); err != nil {
		return SeriesRow{}, err
	}
	return row, nil
}

// ErrExhausted reports that the synthetic number space of the generation is used up.
var ErrExhausted = fmt.Errorf("spatiul de numere sintetic este epuizat")

// ListSeries reads the allocated intervals; reading never allocates.
func ListSeries(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, provider, category, orgUnit, subUnit string, loc *time.Location) ([]SeriesRow, error) {
	rows, err := q.Query(ctx, `SELECT id, series, first_no, last_no, valid_from::text, (generated_sim AT TIME ZONE $6)::date::text, org_unit_code, sub_unit_code, is_online
		FROM rx_series WHERE generation_id=$1 AND provider_id=$2 AND category_code=$3 AND org_unit_code=$4 AND sub_unit_code=$5 ORDER BY id`,
		gen, provider, category, orgUnit, subUnit, loc.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SeriesRow
	for rows.Next() {
		var r SeriesRow
		if err := rows.Scan(&r.ID, &r.Series, &r.First, &r.Last, &r.ValidFrom, &r.Generated, &r.OrgUnit, &r.SubUnit, &r.Online); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FixtureDoc builds a valid, fully synthetic prescription for the preloaded scenario.
func FixtureDoc(appID, series string, no int64, issued string) *Doc {
	return &Doc{
		Req: map[string]string{"providerCode": "99000001", "insuranceHouse": "SIMCAS", "contractNo": "C001", "contractType": "MF", "reportDate": "2026-12-17"},
		Rx: map[string]string{"AppID": appID, "series": series, "no": Pad(no), "physicianStencilNo": "SIM001", "physicianContract": "C001", "physicianContractType": "MF",
			"physicianUIC": "99000001", "source": "0", "pacientType": "ASIGURAT", "prescriptionDate": "2026-12-17", "personCID": fmt.Sprintf("%020d", 1), "sex": "1",
			"birthdate": "1990-01-01", "citizenship": "RO", "merNo": "SYNMER1", "reportedOnline": "1", "issuedType": issued, "houseCallPrescription": "false", "physicianValidated": "2"},
		Drugs: []map[string]string{{"AppID": appID + "d1", "pos": "1", "drugCode": "SYNDRG01", "activeSubstance": "SYNSUBST", "dose": "1", "byProtocol": "false", "supplyType": "2", "issuedType": issued}},
	}
}

// SeedFixtures preloads the scenario `sipe-baseline`: one block of 20 numbers for SIM-A, a
// prescribed prescription shared with the fictional pharmacy (number 1), a
// `dispensed_fixture` shared with it (number 2, only to test the refusal of its
// cancellation) and a prescribed one that is not shared (number 3).
func SeedFixtures(ctx context.Context, tx pgx.Tx, gen int64, now time.Time, loc *time.Location) error {
	row, err := Allocate(ctx, tx, Alloc{Gen: gen, Provider: "SIM-A", Category: PrescriberCategory, OrgUnit: "SIMCAS", Online: true, Quantity: 20, ValidFrom: "2026-01-01"}, now, loc)
	if err != nil {
		return err
	}
	for _, f := range []struct {
		n      int64
		state  string
		issued string
		share  bool
	}{{1, "prescribed", "0", true}, {2, "dispensed_fixture", "1", true}, {3, "prescribed", "0", false}} {
		d := FixtureDoc(fmt.Sprintf("FX%d", f.n), row.Series, f.n, f.issued)
		id := uuid.New()
		if _, err := tx.Exec(ctx, `UPDATE rx_numbers SET state=$4, version=version+1, prescription_id=$5 WHERE generation_id=$1 AND series=$2 AND no=$3`, gen, row.Series, f.n, f.state, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO prescriptions (id,generation_id,provider_id,series,no,stencil,contract_no,prescription_date,state,ref_id,doc,content_hash,created_sim,updated_sim)
			VALUES ($1,$2,'SIM-A',$3,$4,'SIM001','C001','2026-12-17',$5,nextval('rx_ref_seq'),$6,$7,$8,$8)`, id, gen, row.Series, f.n, f.state, d, d.Hash(), now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO rx_events (generation_id,series,no,prescription_id,kind,to_state,actor,at_sim) VALUES ($1,$2,$3,$4,'preloaded',$5,'scenario',$6)`, gen, row.Series, f.n, id, f.state, now); err != nil {
			return err
		}
		if f.share {
			if _, err := tx.Exec(ctx, `INSERT INTO rx_shares (generation_id,prescription_id,pharmacy_provider_id,created_sim) VALUES ($1,$2,'SIM-FARM',$3)`, gen, id, now); err != nil {
				return err
			}
		}
	}
	return nil
}
