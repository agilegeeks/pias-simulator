// Package card implements the virtual card reader of the PIAS simulator (spec section 13):
// readers, simulated card insertions, test-only sessions and artifacts. It is a local
// project protocol; it never imitates a production card service and never sees a PIN.
//
// All state lives in PostgreSQL and is generation-scoped, so a scenario reset invalidates
// readers, sessions and artifacts atomically with the rest of the data set.
package card

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

// Reader states (card states are kept separately on the card).
const (
	StateDisconnected  = "disconnected"
	StateEmpty         = "empty"
	StateInserted      = "inserted"
	StateAuthenticated = "authenticated"
)

// Config holds the card agent settings.
type Config struct {
	SessionTTL     time.Duration // simulated time
	MaxWrongPIN    int           // wrong simulated PIN results before the card blocks
	PairingTTL     time.Duration // real time
	AllowedOrigins []string
	AllowedHosts   []string
	Location       *time.Location
}

// DefaultConfig returns the documented defaults.
func DefaultConfig(loc *time.Location) Config {
	return Config{
		SessionTTL: 5 * time.Minute, MaxWrongPIN: 3, PairingTTL: 10 * time.Minute, Location: loc,
		AllowedOrigins: []string{"https://localhost:3000"},
		AllowedHosts:   []string{"localhost:8090", "127.0.0.1:8090", "card:8090"},
	}
}

// Service is the card engine shared by the agent HTTP listener and the admin API.
type Service struct {
	St     *store.Store
	Faults *faults.Engine
	Cfg    Config
	Log    *slog.Logger
}

// Error is a stable, local error: code and HTTP status never carry residual signatures.
type Error struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func fail(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

func (e *Error) with(k string, v any) *Error {
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details[k] = v
	return e
}

// Call carries per-request context out of the engine (trace and applied fault).
type Call struct {
	Trace   string
	Gen     int64
	FaultID string
}

var (
	reServiceID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	reDigest    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reAlias     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	reStencil   = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)
	reContext   = regexp.MustCompile(`^[A-Za-z0-9 ._:/-]{1,64}$`)
	reInsertion = regexp.MustCompile(`^ins-[0-9a-f]{16}$`)
	reReader    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func randToken(prefix string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func digestOf(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func internal(err error) *Error {
	_ = err
	return fail(500, "SIM_INTERNAL", "Eroare interna")
}

// ---------------------------------------------------------------------- rows & views

type readerRow struct {
	ID, Label     string
	Connected     bool
	NetworkUp     bool
	PinMode       string
	CardAlias     *string
	InsertionID   *string
	Authenticated bool
	Seq           int
}

type cardRow struct {
	Alias, Kind, State, Person string
	WrongPins                  int
}

func (r *readerRow) state() string {
	switch {
	case !r.Connected:
		return StateDisconnected
	case r.CardAlias == nil:
		return StateEmpty
	case r.Authenticated:
		return StateAuthenticated
	}
	return StateInserted
}

// CardView is the public image of a card.
type CardView struct {
	Alias     string `json:"alias"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Person    string `json:"person_alias"`
	WrongPins int    `json:"wrong_pin_count"`
}

// ReaderView is the public image of a reader (agent and admin).
type ReaderView struct {
	ID               string    `json:"id"`
	Label            string    `json:"label"`
	State            string    `json:"state"`
	Connected        bool      `json:"connected"`
	Network          string    `json:"network"`
	PinMode          string    `json:"pin_mode"`
	CardPresent      bool      `json:"card_present"`
	Card             *CardView `json:"card,omitempty"`
	InsertionID      string    `json:"insertion_id,omitempty"`
	InsertionSeq     int       `json:"insertion_generation"`
	ActiveSessions   int       `json:"active_sessions"`
	PendingLocal     int       `json:"pending_local_services"`
	Capabilities     []string  `json:"capabilities"`
	Simulated        bool      `json:"simulated"`
	MaxWrongPINCount int       `json:"max_wrong_pins"`
}

func (s *Service) view(ctx context.Context, q querier, gen int64, r *readerRow, c *cardRow) (*ReaderView, error) {
	v := &ReaderView{ID: r.ID, Label: r.Label, State: r.state(), Connected: r.Connected, Network: "online", PinMode: r.PinMode,
		CardPresent: r.CardAlias != nil, InsertionSeq: r.Seq, Simulated: true, MaxWrongPINCount: s.Cfg.MaxWrongPIN,
		Capabilities: []string{"authenticate", "sign-service", "logout", "reconcile", "offline-deferred"}}
	if !r.NetworkUp {
		v.Network = "offline"
	}
	if r.InsertionID != nil {
		v.InsertionID = *r.InsertionID
	}
	if c != nil {
		v.Card = &CardView{Alias: c.Alias, Kind: c.Kind, State: c.State, Person: c.Person, WrongPins: c.WrongPins}
	}
	if r.InsertionID != nil {
		if err := q.QueryRow(ctx, `SELECT count(*) FROM card_sessions WHERE generation_id=$1 AND reader_id=$2 AND insertion_id=$3 AND revoked_real IS NULL`,
			gen, r.ID, *r.InsertionID).Scan(&v.ActiveSessions); err != nil {
			return nil, err
		}
	}
	if err := q.QueryRow(ctx, `SELECT count(*) FROM card_local_services WHERE generation_id=$1 AND reader_id=$2 AND status='pending_reconciliation'`,
		gen, r.ID).Scan(&v.PendingLocal); err != nil {
		return nil, err
	}
	return v, nil
}

func loadReader(ctx context.Context, q querier, gen int64, id string, lock bool) (*readerRow, *cardRow, *Error) {
	if !reReader.MatchString(id) {
		return nil, nil, fail(404, "SIM_READER_UNKNOWN", "Cititor necunoscut")
	}
	sql := `SELECT id,label,connected,network_up,pin_mode,card_alias,insertion_id,authenticated,insertion_seq FROM card_readers WHERE generation_id=$1 AND id=$2`
	if lock {
		sql += ` FOR UPDATE`
	}
	r := &readerRow{}
	err := q.QueryRow(ctx, sql, gen, id).Scan(&r.ID, &r.Label, &r.Connected, &r.NetworkUp, &r.PinMode, &r.CardAlias, &r.InsertionID, &r.Authenticated, &r.Seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, fail(404, "SIM_READER_UNKNOWN", "Cititor necunoscut")
	}
	if err != nil {
		return nil, nil, internal(err)
	}
	var c *cardRow
	if r.CardAlias != nil {
		c = &cardRow{}
		csql := `SELECT alias,kind,state,person_alias,wrong_pins FROM card_cards WHERE generation_id=$1 AND alias=$2`
		if lock {
			csql += ` FOR UPDATE`
		}
		if err := q.QueryRow(ctx, csql, gen, *r.CardAlias).Scan(&c.Alias, &c.Kind, &c.State, &c.Person, &c.WrongPins); err != nil {
			return nil, nil, internal(err)
		}
	}
	return r, c, nil
}

// Readers lists the readers of a generation.
func (s *Service) Readers(ctx context.Context, gen int64) ([]*ReaderView, *Error) {
	rows, err := s.St.Pool.Query(ctx, `SELECT id FROM card_readers WHERE generation_id=$1 ORDER BY id`, gen)
	if err != nil {
		return nil, internal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, internal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []*ReaderView{}
	for _, id := range ids {
		v, e := s.Reader(ctx, gen, id)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, nil
}

// Reader returns one reader view.
func (s *Service) Reader(ctx context.Context, gen int64, id string) (*ReaderView, *Error) {
	r, c, e := loadReader(ctx, s.St.Pool, gen, id, false)
	if e != nil {
		return nil, e
	}
	v, err := s.view(ctx, s.St.Pool, gen, r, c)
	if err != nil {
		return nil, internal(err)
	}
	return v, nil
}

// Cards lists the issued synthetic cards.
func (s *Service) Cards(ctx context.Context, gen int64) ([]CardView, *Error) {
	rows, err := s.St.Pool.Query(ctx, `SELECT alias,kind,state,person_alias,wrong_pins FROM card_cards WHERE generation_id=$1 ORDER BY alias`, gen)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []CardView{}
	for rows.Next() {
		var c CardView
		if err := rows.Scan(&c.Alias, &c.Kind, &c.State, &c.Person, &c.WrongPins); err != nil {
			return nil, internal(err)
		}
		out = append(out, c)
	}
	return out, nil
}

// LocalService is a service confirmed offline and still pending reconciliation.
type LocalService struct {
	ServiceID string `json:"service_id"`
	ReaderID  string `json:"reader_id"`
	CardAlias string `json:"card_alias"`
	Status    string `json:"status"`
	Created   string `json:"created_at"`
}

// LocalServices lists offline services of a reader.
func (s *Service) LocalServices(ctx context.Context, gen int64, readerID string) ([]LocalService, *Error) {
	rows, err := s.St.Pool.Query(ctx, `SELECT service_id,reader_id,card_alias,status,created_sim FROM card_local_services WHERE generation_id=$1 AND reader_id=$2 ORDER BY created_sim, service_id`, gen, readerID)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []LocalService{}
	for rows.Next() {
		var l LocalService
		var t time.Time
		if err := rows.Scan(&l.ServiceID, &l.ReaderID, &l.CardAlias, &l.Status, &t); err != nil {
			return nil, internal(err)
		}
		l.Created = t.In(s.Cfg.Location).Format(time.RFC3339)
		out = append(out, l)
	}
	return out, nil
}

// ---------------------------------------------------------------------- operator events

// Event is an operator-side physical event (admin API, spec 11 and 13).
type Event struct {
	Type      string `json:"type"`
	CardAlias string `json:"card_alias,omitempty"`
}

var eventTypes = map[string]bool{"insert": true, "remove": true, "pin_ok": true, "pin_wrong": true, "disconnect": true, "connect": true,
	"block": true, "reset_card": true, "network_loss": true, "network_return": true}

// EventTypes lists the supported event types (for documentation and the UI).
func EventTypes() []string {
	return []string{"insert", "remove", "pin_ok", "pin_wrong", "disconnect", "connect", "block", "reset_card", "network_loss", "network_return"}
}

func revokeSessions(ctx context.Context, tx pgx.Tx, gen int64, readerID, insertionID, reason string) error {
	_, err := tx.Exec(ctx, `UPDATE card_sessions SET revoked_real=now(), revoke_reason=$4 WHERE generation_id=$1 AND reader_id=$2 AND insertion_id=$3 AND revoked_real IS NULL`,
		gen, readerID, insertionID, reason)
	return err
}

func endInsertion(ctx context.Context, tx pgx.Tx, gen int64, r *readerRow, reason string) error {
	if r.InsertionID == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE card_insertions SET removed_real=now(), end_reason=$3 WHERE generation_id=$1 AND insertion_id=$2 AND removed_real IS NULL`, gen, *r.InsertionID, reason); err != nil {
		return err
	}
	return revokeSessions(ctx, tx, gen, r.ID, *r.InsertionID, reason)
}

func newInsertion(ctx context.Context, tx pgx.Tx, gen int64, r *readerRow, alias string) error {
	id := "ins-" + randHex(8)
	if _, err := tx.Exec(ctx, `INSERT INTO card_insertions (generation_id,insertion_id,reader_id,card_alias) VALUES ($1,$2,$3,$4)`, gen, id, r.ID, alias); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE card_readers SET card_alias=$3, insertion_id=$4, authenticated=false, insertion_seq=insertion_seq+1, updated_real=now() WHERE generation_id=$1 AND id=$2`, gen, r.ID, alias, id)
	return err
}

// ApplyEvent applies an operator event to a reader and returns its new view. It never
// takes the reader's busy lock: an operator can always pull the card out.
func (s *Service) ApplyEvent(ctx context.Context, gen int64, readerID string, ev Event, actor, trace string) (*ReaderView, *Error) {
	if !eventTypes[ev.Type] {
		return nil, fail(422, "SIM_EVENT_UNKNOWN", "Tip de eveniment necunoscut").with("allowed", EventTypes())
	}
	if ev.CardAlias != "" && !reAlias.MatchString(ev.CardAlias) {
		return nil, fail(400, "SIM_BAD_REQUEST", "card_alias invalid")
	}
	var outErr *Error
	err := s.St.WithTx(ctx, func(tx pgx.Tx) error {
		outErr = nil
		if err := store.RequireActive(ctx, tx, gen); err != nil {
			return err
		}
		r, c, e := loadReader(ctx, tx, gen, readerID, true)
		if e != nil {
			outErr = e
			return nil
		}
		reject := func(status int, code, msg string) error {
			outErr = fail(status, code, msg)
			return nil
		}
		upd := func(sql string, args ...any) error {
			_, err := tx.Exec(ctx, sql, append([]any{gen, r.ID}, args...)...)
			return err
		}
		switch ev.Type {
		case "insert":
			if !r.Connected {
				return reject(409, "SIM_READER_DISCONNECTED", "Cititorul este deconectat")
			}
			if r.CardAlias != nil {
				return reject(409, "SIM_READER_OCCUPIED", "Cititorul contine deja un card")
			}
			if ev.CardAlias == "" {
				return reject(400, "SIM_BAD_REQUEST", "card_alias este obligatoriu pentru insert")
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM card_cards WHERE generation_id=$1 AND alias=$2`, gen, ev.CardAlias).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return reject(422, "SIM_CARD_NOT_ISSUED", "Cardul nu a fost emis in acest scenariu si nu poate fi introdus")
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM card_readers WHERE generation_id=$1 AND card_alias=$2`, gen, ev.CardAlias).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return reject(409, "SIM_CARD_IN_USE", "Cardul se afla deja intr-un alt cititor")
			}
			return newInsertion(ctx, tx, gen, r, ev.CardAlias)
		case "remove":
			if r.CardAlias == nil {
				return reject(409, "SIM_READER_EMPTY", "Cititorul nu contine niciun card")
			}
			if err := endInsertion(ctx, tx, gen, r, "card_removed"); err != nil {
				return err
			}
			return upd(`UPDATE card_readers SET card_alias=NULL, insertion_id=NULL, authenticated=false, updated_real=now() WHERE generation_id=$1 AND id=$2`)
		case "pin_ok", "pin_wrong":
			return upd(`UPDATE card_readers SET pin_mode=$3, updated_real=now() WHERE generation_id=$1 AND id=$2`, ev.Type)
		case "disconnect":
			if !r.Connected {
				return reject(409, "SIM_READER_DISCONNECTED", "Cititorul este deja deconectat")
			}
			if err := endInsertion(ctx, tx, gen, r, "reader_disconnected"); err != nil {
				return err
			}
			return upd(`UPDATE card_readers SET connected=false, insertion_id=NULL, authenticated=false, updated_real=now() WHERE generation_id=$1 AND id=$2`)
		case "connect":
			if r.Connected {
				return reject(409, "SIM_READER_CONNECTED", "Cititorul este deja conectat")
			}
			if err := upd(`UPDATE card_readers SET connected=true, updated_real=now() WHERE generation_id=$1 AND id=$2`); err != nil {
				return err
			}
			if r.CardAlias != nil { // a reconnected reader re-reads the card: new insertion ID
				return newInsertion(ctx, tx, gen, r, *r.CardAlias)
			}
		case "block":
			alias := ev.CardAlias
			if alias == "" && r.CardAlias != nil {
				alias = *r.CardAlias
			}
			if alias == "" {
				return reject(400, "SIM_BAD_REQUEST", "Nu exista un card de blocat; indica card_alias")
			}
			ct, err := tx.Exec(ctx, `UPDATE card_cards SET state='blocked' WHERE generation_id=$1 AND alias=$2`, gen, alias)
			if err != nil {
				return err
			}
			if ct.RowsAffected() == 0 {
				return reject(422, "SIM_CARD_NOT_ISSUED", "Cardul nu a fost emis in acest scenariu")
			}
			if c != nil && c.Alias == alias {
				if err := revokeSessions(ctx, tx, gen, r.ID, *r.InsertionID, "card_blocked"); err != nil {
					return err
				}
				return upd(`UPDATE card_readers SET authenticated=false, updated_real=now() WHERE generation_id=$1 AND id=$2`)
			}
			// the card may sit in another reader
			_, err = tx.Exec(ctx, `UPDATE card_sessions SET revoked_real=now(), revoke_reason='card_blocked' WHERE generation_id=$1 AND revoked_real IS NULL AND insertion_id IN (SELECT insertion_id FROM card_readers WHERE generation_id=$1 AND card_alias=$2)`, gen, alias)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE card_readers SET authenticated=false WHERE generation_id=$1 AND card_alias=$2`, gen, alias)
			return err
		case "reset_card":
			alias := ev.CardAlias
			if alias == "" && r.CardAlias != nil {
				alias = *r.CardAlias
			}
			if alias == "" {
				return reject(400, "SIM_BAD_REQUEST", "indica card_alias")
			}
			ct, err := tx.Exec(ctx, `UPDATE card_cards SET state='active', wrong_pins=0 WHERE generation_id=$1 AND alias=$2 AND state='blocked'`, gen, alias)
			if err != nil {
				return err
			}
			if ct.RowsAffected() == 0 {
				return reject(409, "SIM_CARD_NOT_BLOCKED", "Resetarea administrativa se aplica doar unui card blocat")
			}
		case "network_loss":
			return upd(`UPDATE card_readers SET network_up=false, updated_real=now() WHERE generation_id=$1 AND id=$2`)
		case "network_return":
			return upd(`UPDATE card_readers SET network_up=true, updated_real=now() WHERE generation_id=$1 AND id=$2`)
		}
		return nil
	})
	if errors.Is(err, store.ErrGenerationChanged) {
		return nil, fail(409, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat")
	}
	if err != nil {
		return nil, internal(err)
	}
	if outErr != nil {
		return nil, outErr
	}
	now, _ := s.St.SimNow(ctx, gen)
	_ = store.Audit(ctx, s.St.Pool, gen, trace, actor, "reader.event", map[string]any{"reader": readerID, "type": ev.Type, "card_alias": ev.CardAlias}, &now)
	return s.Reader(ctx, gen, readerID)
}

// ---------------------------------------------------------------------- busy lock

func lockKey(gen int64, id string) int64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "pias-card/%d/%s", gen, id)
	return int64(h.Sum64())
}

// lockReader enforces one user per reader: a concurrent incompatible request gets 409.
func (s *Service) lockReader(ctx context.Context, gen int64, id string) (func(), *Error) {
	conn, err := s.St.Pool.Acquire(ctx)
	if err != nil {
		return nil, internal(err)
	}
	key := lockKey(gen, id)
	var ok bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&ok); err != nil {
		conn.Release()
		return nil, internal(err)
	}
	if !ok {
		conn.Release()
		return nil, fail(409, "SIM_READER_BUSY", "Cititorul este folosit de o alta cerere")
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
		conn.Release()
	}, nil
}

// ---------------------------------------------------------------------- fault hook

// midFault applies one card_action fault between verification and commit of an agent
// operation (the "during signing" window). It returns the effect that the commit stage
// must honour, or an error that ends the operation without any state change.
func (s *Service) midFault(ctx context.Context, c *Call, readerID, op string) (string, *Error) {
	if s.Faults == nil {
		return "", nil
	}
	now, _ := s.St.SimNow(ctx, c.Gen)
	ap, err := s.Faults.Apply(ctx, c.Gen, faults.PhaseCardAction, faults.MatchCtx{Service: "card", Operation: op}, c.Trace, &now)
	if err != nil {
		return "", internal(err)
	}
	if ap == nil {
		return "", nil
	}
	c.FaultID = ap.RuleID
	switch ap.Effect.Type {
	case "latency":
		d := time.Duration(ap.Effect.LatencyMs) * time.Millisecond
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return "", fail(499, "SIM_CANCELLED", "Cerere anulata")
		}
		return "latency", nil
	case "unavailable":
		return "", fail(503, "SIM_CARD_UNAVAILABLE", "Serviciul de card este indisponibil (defect simulat)").with("fault_id", ap.RuleID)
	case "reader_disconnected":
		_, _ = s.ApplyEvent(ctx, c.Gen, readerID, Event{Type: "disconnect"}, "fault:"+ap.RuleID, c.Trace)
		return "reader_disconnected", nil
	case "card_removed":
		_, _ = s.ApplyEvent(ctx, c.Gen, readerID, Event{Type: "remove"}, "fault:"+ap.RuleID, c.Trace)
		return "card_removed", nil
	case "pin_wrong":
		return "pin_wrong", nil
	}
	return "", nil
}

// ---------------------------------------------------------------------- checks

func checkPresent(r *readerRow, c *cardRow, insertionID string) *Error {
	switch {
	case !r.Connected:
		return fail(503, "SIM_READER_DISCONNECTED", "Cititorul este deconectat")
	case r.CardAlias == nil || c == nil:
		return fail(409, "SIM_CARD_ABSENT", "Nu exista card in cititor")
	}
	return nil
}

func checkInsertion(r *readerRow, c *cardRow, insertionID string) *Error {
	if r.InsertionID == nil || *r.InsertionID != insertionID {
		return fail(409, "SIM_INSERTION_STALE", "ID-ul de inserare nu mai corespunde cardului din cititor")
	}
	switch c.State {
	case "blocked":
		return fail(423, "SIM_CARD_BLOCKED", "Cardul este blocat; este necesara resetarea administrativa de test")
	case "expired":
		return fail(409, "SIM_CARD_EXPIRED", "Cardul a expirat")
	case "inactive":
		return fail(409, "SIM_CARD_INACTIVE", "Cardul este inactiv")
	}
	return nil
}

// ---------------------------------------------------------------------- authenticate

// AuthIn is the authenticate request. There is deliberately no PIN field.
type AuthIn struct {
	InsertionID string `json:"insertion_id"`
	Context     string `json:"context"`
}

// AuthOut is the response of a successful authentication.
type AuthOut struct {
	Simulated    bool   `json:"simulated"`
	Session      string `json:"session"`
	ReaderID     string `json:"reader_id"`
	InsertionID  string `json:"insertion_id"`
	CardAlias    string `json:"card_alias"`
	GenerationID int64  `json:"generation_id"`
	ExpiresAt    string `json:"expires_at"`
}

// Authenticate evaluates the simulated PIN result of the scenario; no PIN is ever read.
func (s *Service) Authenticate(ctx context.Context, c *Call, readerID string, in AuthIn) (*AuthOut, *Error) {
	if !reInsertion.MatchString(in.InsertionID) {
		return nil, fail(400, "SIM_BAD_REQUEST", "insertion_id invalid")
	}
	if !reContext.MatchString(in.Context) {
		return nil, fail(400, "SIM_BAD_REQUEST", "context invalid")
	}
	release, e := s.lockReader(ctx, c.Gen, readerID)
	if e != nil {
		return nil, e
	}
	defer release()
	r, cd, e := loadReader(ctx, s.St.Pool, c.Gen, readerID, false)
	if e != nil {
		return nil, e
	}
	if e := checkPresent(r, cd, in.InsertionID); e != nil {
		return nil, e
	}
	if e := checkInsertion(r, cd, in.InsertionID); e != nil {
		return nil, e
	}
	fx, e := s.midFault(ctx, c, readerID, "authenticate")
	if e != nil {
		return nil, e
	}
	now, err := s.St.SimNow(ctx, c.Gen)
	if err != nil {
		return nil, internal(err)
	}
	var out *AuthOut
	var outErr *Error
	err = s.St.WithTx(ctx, func(tx pgx.Tx) error {
		out, outErr = nil, nil
		if err := store.RequireActive(ctx, tx, c.Gen); err != nil {
			return err
		}
		r, cd, e := loadReader(ctx, tx, c.Gen, readerID, true)
		if e != nil {
			outErr = e
			return nil
		}
		if e := checkPresent(r, cd, in.InsertionID); e != nil {
			outErr = e
			return nil
		}
		if e := checkInsertion(r, cd, in.InsertionID); e != nil {
			outErr = e
			return nil
		}
		pin := r.PinMode
		if fx == "pin_wrong" {
			pin = "pin_wrong"
		}
		if pin == "pin_wrong" {
			n := cd.WrongPins + 1
			state := cd.State
			if n >= s.Cfg.MaxWrongPIN {
				state = "blocked"
			}
			if _, err := tx.Exec(ctx, `UPDATE card_cards SET wrong_pins=$3, state=$4 WHERE generation_id=$1 AND alias=$2`, c.Gen, cd.Alias, n, state); err != nil {
				return err
			}
			if err := revokeSessions(ctx, tx, c.Gen, r.ID, *r.InsertionID, "pin_wrong"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE card_readers SET authenticated=false WHERE generation_id=$1 AND id=$2`, c.Gen, r.ID); err != nil {
				return err
			}
			if state == "blocked" {
				outErr = fail(423, "SIM_CARD_BLOCKED", "Cardul a fost blocat dupa prea multe rezultate PIN gresite").with("attempts_remaining", 0)
			} else {
				outErr = fail(401, "SIM_PIN_WRONG", "Rezultat PIN gresit (simulat)").with("attempts_remaining", s.Cfg.MaxWrongPIN-n)
			}
			return nil // commit the strike: a failed attempt is persistent
		}
		if _, err := tx.Exec(ctx, `UPDATE card_cards SET wrong_pins=0 WHERE generation_id=$1 AND alias=$2`, c.Gen, cd.Alias); err != nil {
			return err
		}
		if err := revokeSessions(ctx, tx, c.Gen, r.ID, *r.InsertionID, "superseded"); err != nil {
			return err
		}
		token := randToken("sim-card-session-", 24)
		exp := now.Add(s.Cfg.SessionTTL)
		if _, err := tx.Exec(ctx, `INSERT INTO card_sessions (generation_id,token_digest,reader_id,insertion_id,context,created_sim,expires_sim) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			c.Gen, digestOf(token), r.ID, *r.InsertionID, in.Context, now, exp); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE card_readers SET authenticated=true, updated_real=now() WHERE generation_id=$1 AND id=$2`, c.Gen, r.ID); err != nil {
			return err
		}
		out = &AuthOut{Simulated: true, Session: token, ReaderID: r.ID, InsertionID: *r.InsertionID, CardAlias: cd.Alias, GenerationID: c.Gen,
			ExpiresAt: exp.In(s.Cfg.Location).Format(time.RFC3339)}
		return nil
	})
	if errors.Is(err, store.ErrGenerationChanged) {
		return nil, fail(409, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat")
	}
	if err != nil {
		return nil, internal(err)
	}
	if outErr != nil {
		return nil, outErr
	}
	return out, nil
}

// ---------------------------------------------------------------------- sessions

type sessionRow struct {
	ReaderID, InsertionID string
	Expires               time.Time
	Revoked               bool
}

func loadSession(ctx context.Context, q querier, gen int64, token string) (*sessionRow, *Error) {
	if len(token) < 16 || len(token) > 128 {
		return nil, fail(401, "SIM_SESSION_INVALID", "Sesiune de card invalida")
	}
	var sr sessionRow
	var revoked *time.Time
	err := q.QueryRow(ctx, `SELECT reader_id,insertion_id,expires_sim,revoked_real FROM card_sessions WHERE generation_id=$1 AND token_digest=$2`, gen, digestOf(token)).
		Scan(&sr.ReaderID, &sr.InsertionID, &sr.Expires, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fail(401, "SIM_SESSION_INVALID", "Sesiune de card invalida")
	}
	if err != nil {
		return nil, internal(err)
	}
	sr.Revoked = revoked != nil
	return &sr, nil
}

// checkSession validates the session against the reader state and the simulated time.
func checkSession(sr *sessionRow, r *readerRow, now time.Time) *Error {
	if sr.Revoked || sr.ReaderID != r.ID || r.InsertionID == nil || sr.InsertionID != *r.InsertionID || !r.Authenticated {
		return fail(401, "SIM_SESSION_INVALID", "Sesiune de card invalida sau invalidata")
	}
	if !now.Before(sr.Expires) {
		return fail(401, "SIM_SESSION_EXPIRED", "Sesiunea de card a expirat")
	}
	return nil
}

// LogoutIn ends a session without removing the card.
type LogoutIn struct {
	Session     string `json:"session"`
	InsertionID string `json:"insertion_id"`
}

// Logout cancels the session of the reader but leaves the card inserted.
func (s *Service) Logout(ctx context.Context, c *Call, readerID string, in LogoutIn) (map[string]any, *Error) {
	if !reInsertion.MatchString(in.InsertionID) {
		return nil, fail(400, "SIM_BAD_REQUEST", "insertion_id invalid")
	}
	release, e := s.lockReader(ctx, c.Gen, readerID)
	if e != nil {
		return nil, e
	}
	defer release()
	now, err := s.St.SimNow(ctx, c.Gen)
	if err != nil {
		return nil, internal(err)
	}
	var outErr *Error
	err = s.St.WithTx(ctx, func(tx pgx.Tx) error {
		outErr = nil
		if err := store.RequireActive(ctx, tx, c.Gen); err != nil {
			return err
		}
		r, cd, e := loadReader(ctx, tx, c.Gen, readerID, true)
		if e != nil {
			outErr = e
			return nil
		}
		if e := checkPresent(r, cd, in.InsertionID); e != nil {
			outErr = e
			return nil
		}
		sr, e := loadSession(ctx, tx, c.Gen, in.Session)
		if e != nil {
			outErr = e
			return nil
		}
		if e := checkSession(sr, r, now); e != nil {
			outErr = e
			return nil
		}
		if in.InsertionID != *r.InsertionID {
			outErr = fail(409, "SIM_INSERTION_STALE", "ID-ul de inserare nu mai corespunde cardului din cititor")
			return nil
		}
		if err := revokeSessions(ctx, tx, c.Gen, r.ID, *r.InsertionID, "logout"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE card_readers SET authenticated=false, updated_real=now() WHERE generation_id=$1 AND id=$2`, c.Gen, r.ID)
		return err
	})
	if errors.Is(err, store.ErrGenerationChanged) {
		return nil, fail(409, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat")
	}
	if err != nil {
		return nil, internal(err)
	}
	if outErr != nil {
		return nil, outErr
	}
	return map[string]any{"simulated": true, "status": "logged_out", "reader_id": readerID}, nil
}

// ---------------------------------------------------------------------- sign-service

// SignIn asks the card to confirm exactly one service.
type SignIn struct {
	Session          string `json:"session"`
	InsertionID      string `json:"insertion_id"`
	ServiceID        string `json:"service_id"`
	PatientAlias     string `json:"patient_alias"`
	PhysicianStencil string `json:"physician_stencil"`
	Digest           string `json:"digest"`
}

// SignOut is the test-only artifact (simulated=true). It is not a production signature.
type SignOut struct {
	Simulated    bool   `json:"simulated"`
	Artifact     string `json:"artifact"`
	GenerationID int64  `json:"generation_id"`
	InsertionID  string `json:"insertion_id"`
	CardAlias    string `json:"card_alias"`
	ServiceID    string `json:"service_id"`
	Digest       string `json:"digest"`
	IssuedAt     string `json:"issued_at"`
	Via          string `json:"via"`
	Replayed     bool   `json:"replayed"`
}

// PendingOut is returned (HTTP 202) when the service was kept locally while offline.
type PendingOut struct {
	Simulated bool   `json:"simulated"`
	Status    string `json:"status"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	ServiceID string `json:"service_id"`
	ReaderID  string `json:"reader_id"`
	CardAlias string `json:"card_alias"`
	Digest    string `json:"digest"`
}

func (s *Service) validateSign(in SignIn) *Error {
	switch {
	case !reInsertion.MatchString(in.InsertionID):
		return fail(400, "SIM_BAD_REQUEST", "insertion_id invalid")
	case !reServiceID.MatchString(in.ServiceID):
		return fail(400, "SIM_BAD_REQUEST", "service_id invalid")
	case !reAlias.MatchString(in.PatientAlias):
		return fail(400, "SIM_BAD_REQUEST", "patient_alias invalid")
	case !reStencil.MatchString(in.PhysicianStencil):
		return fail(400, "SIM_BAD_REQUEST", "physician_stencil invalid")
	case !reDigest.MatchString(in.Digest):
		return fail(400, "SIM_BAD_REQUEST", "digest trebuie sa fie SHA-256 hexazecimal (64 caractere mici)")
	}
	return nil
}

// verifySign runs every check of a signing request against a consistent view.
func (s *Service) verifySign(ctx context.Context, q querier, gen int64, r *readerRow, cd *cardRow, in SignIn, now time.Time) *Error {
	if e := checkPresent(r, cd, in.InsertionID); e != nil {
		return e
	}
	sr, e := loadSession(ctx, q, gen, in.Session)
	if e != nil {
		return e
	}
	if e := checkSession(sr, r, now); e != nil {
		return e
	}
	if e := checkInsertion(r, cd, in.InsertionID); e != nil {
		return e
	}
	if cd.Person != in.PatientAlias {
		return fail(422, "SIM_PATIENT_MISMATCH", "Cardul inserat nu apartine pacientului indicat")
	}
	var n int
	civil := now.In(s.Cfg.Location).Format("2006-01-02")
	if err := q.QueryRow(ctx, `SELECT count(*) FROM contract_physicians WHERE generation_id=$1 AND stencil=$2 AND valid_during @> $3::date`, gen, in.PhysicianStencil, civil).Scan(&n); err != nil {
		return internal(err)
	}
	if n == 0 {
		return fail(422, "SIM_PHYSICIAN_NOT_ACTIVE", "Medicul nu este activ pe un contract la data simulata")
	}
	return nil
}

// SignService confirms one service with the inserted card. The insertion ID and the
// session are verified again at the end, after the "signing" window (spec 13).
func (s *Service) SignService(ctx context.Context, c *Call, readerID string, in SignIn) (any, int, *Error) {
	if e := s.validateSign(in); e != nil {
		return nil, 0, e
	}
	release, e := s.lockReader(ctx, c.Gen, readerID)
	if e != nil {
		return nil, 0, e
	}
	defer release()
	now, err := s.St.SimNow(ctx, c.Gen)
	if err != nil {
		return nil, 0, internal(err)
	}
	r, cd, e := loadReader(ctx, s.St.Pool, c.Gen, readerID, false)
	if e != nil {
		return nil, 0, e
	}
	if e := s.verifySign(ctx, s.St.Pool, c.Gen, r, cd, in, now); e != nil {
		return nil, 0, e
	}
	fx, e := s.midFault(ctx, c, readerID, "sign-service")
	if e != nil {
		return nil, 0, e
	}
	var out any
	var status int
	var outErr *Error
	err = s.St.WithTx(ctx, func(tx pgx.Tx) error {
		out, status, outErr = nil, 0, nil
		if err := store.RequireActive(ctx, tx, c.Gen); err != nil {
			return err
		}
		r, cd, e := loadReader(ctx, tx, c.Gen, readerID, true)
		if e != nil {
			outErr = e
			return nil
		}
		now, err := store.SimNow(ctx, tx, c.Gen)
		if err != nil {
			return err
		}
		// final re-check: the insertion ID and the session must still be the same
		if e := s.verifySign(ctx, tx, c.Gen, r, cd, in, now); e != nil {
			outErr = e
			return nil
		}
		if fx == "pin_wrong" {
			n := cd.WrongPins + 1
			state := cd.State
			if n >= s.Cfg.MaxWrongPIN {
				state = "blocked"
			}
			if _, err := tx.Exec(ctx, `UPDATE card_cards SET wrong_pins=$3, state=$4 WHERE generation_id=$1 AND alias=$2`, c.Gen, cd.Alias, n, state); err != nil {
				return err
			}
			if err := revokeSessions(ctx, tx, c.Gen, r.ID, *r.InsertionID, "pin_wrong"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE card_readers SET authenticated=false WHERE generation_id=$1 AND id=$2`, c.Gen, r.ID); err != nil {
				return err
			}
			if state == "blocked" {
				outErr = fail(423, "SIM_CARD_BLOCKED", "Cardul a fost blocat dupa prea multe rezultate PIN gresite")
			} else {
				outErr = fail(401, "SIM_PIN_WRONG", "Rezultat PIN gresit (simulat)").with("attempts_remaining", s.Cfg.MaxWrongPIN-n)
			}
			return nil
		}
		same := func(a, b string) bool { return a == b }
		// existing artifact: replay or conflict, never a second artifact
		var ex struct{ artifact, digest, card, patient, physician, insertion string }
		var exTime time.Time
		var via string
		err = tx.QueryRow(ctx, `SELECT artifact,digest,card_alias,patient_alias,physician,insertion_id,created_sim,via FROM card_artifacts WHERE generation_id=$1 AND service_id=$2`, c.Gen, in.ServiceID).
			Scan(&ex.artifact, &ex.digest, &ex.card, &ex.patient, &ex.physician, &ex.insertion, &exTime, &via)
		if err == nil {
			if same(ex.digest, in.Digest) && same(ex.card, cd.Alias) && same(ex.patient, in.PatientAlias) && same(ex.physician, in.PhysicianStencil) {
				out, status = &SignOut{Simulated: true, Artifact: ex.artifact, GenerationID: c.Gen, InsertionID: ex.insertion, CardAlias: ex.card, ServiceID: in.ServiceID,
					Digest: ex.digest, IssuedAt: exTime.In(s.Cfg.Location).Format(time.RFC3339), Via: via, Replayed: true}, 200
				return nil
			}
			outErr = fail(409, "SIM_SERVICE_CONFLICT", "Serviciul a fost deja confirmat cu alte date")
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !r.NetworkUp {
			ct, err := tx.Exec(ctx, `INSERT INTO card_local_services (generation_id,service_id,reader_id,insertion_id,card_alias,digest,physician,patient_alias,status,created_sim)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending_reconciliation',$9) ON CONFLICT DO NOTHING`,
				c.Gen, in.ServiceID, r.ID, *r.InsertionID, cd.Alias, in.Digest, in.PhysicianStencil, in.PatientAlias, now)
			if err != nil {
				return err
			}
			if ct.RowsAffected() == 0 { // already pending: must be the same request
				var dg, cardA, pat, ph string
				if err := tx.QueryRow(ctx, `SELECT digest,card_alias,patient_alias,physician FROM card_local_services WHERE generation_id=$1 AND service_id=$2`, c.Gen, in.ServiceID).Scan(&dg, &cardA, &pat, &ph); err != nil {
					return err
				}
				if !(dg == in.Digest && cardA == cd.Alias && pat == in.PatientAlias && ph == in.PhysicianStencil) {
					outErr = fail(409, "SIM_SERVICE_CONFLICT", "Serviciul este deja in asteptare cu alte date")
					return nil
				}
			}
			out, status = &PendingOut{Simulated: true, Status: "pending_reconciliation", Code: "SIM_CARD_OFFLINE_DEFERRED",
				Message:   "Conectivitate pierduta: serviciul ramane local, in asteptare. Fara artefact pana la reconciliere explicita.",
				ServiceID: in.ServiceID, ReaderID: r.ID, CardAlias: cd.Alias, Digest: in.Digest}, 202
			return nil
		}
		var pending int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM card_local_services WHERE generation_id=$1 AND service_id=$2 AND status='pending_reconciliation'`, c.Gen, in.ServiceID).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			outErr = fail(409, "SIM_RECONCILIATION_REQUIRED", "Serviciul este in asteptare locala; foloseste reconcilierea explicita")
			return nil
		}
		art := randToken("SIMCARD-1.", 24)
		if _, err := tx.Exec(ctx, `INSERT INTO card_artifacts (generation_id,service_id,artifact,insertion_id,card_alias,digest,physician,patient_alias,created_sim,via)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'online')`, c.Gen, in.ServiceID, art, *r.InsertionID, cd.Alias, in.Digest, in.PhysicianStencil, in.PatientAlias, now); err != nil {
			return err
		}
		out, status = &SignOut{Simulated: true, Artifact: art, GenerationID: c.Gen, InsertionID: *r.InsertionID, CardAlias: cd.Alias, ServiceID: in.ServiceID,
			Digest: in.Digest, IssuedAt: now.In(s.Cfg.Location).Format(time.RFC3339), Via: "online"}, 200
		return nil
	})
	if errors.Is(err, store.ErrGenerationChanged) {
		return nil, 0, fail(409, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat")
	}
	if err != nil {
		return nil, 0, internal(err)
	}
	if outErr != nil {
		return nil, 0, outErr
	}
	return out, status, nil
}

// ---------------------------------------------------------------------- reconcile & verify

// ReconcileIn names the locally pending service to finalise.
type ReconcileIn struct {
	ServiceID string `json:"service_id"`
}

// Reconcile turns one pending offline service into an artifact, exactly once.
func (s *Service) Reconcile(ctx context.Context, c *Call, readerID string, in ReconcileIn) (*SignOut, *Error) {
	if !reServiceID.MatchString(in.ServiceID) {
		return nil, fail(400, "SIM_BAD_REQUEST", "service_id invalid")
	}
	release, e := s.lockReader(ctx, c.Gen, readerID)
	if e != nil {
		return nil, e
	}
	defer release()
	var out *SignOut
	var outErr *Error
	err := s.St.WithTx(ctx, func(tx pgx.Tx) error {
		out, outErr = nil, nil
		if err := store.RequireActive(ctx, tx, c.Gen); err != nil {
			return err
		}
		r, _, e := loadReader(ctx, tx, c.Gen, readerID, true)
		if e != nil {
			outErr = e
			return nil
		}
		if !r.NetworkUp {
			outErr = fail(409, "SIM_NETWORK_UNAVAILABLE", "Conectivitatea nu a revenit; reconcilierea nu este posibila")
			return nil
		}
		now, err := store.SimNow(ctx, tx, c.Gen)
		if err != nil {
			return err
		}
		var l struct{ reader, insertion, card, digest, physician, patient, status string }
		err = tx.QueryRow(ctx, `SELECT reader_id,insertion_id,card_alias,digest,physician,patient_alias,status FROM card_local_services WHERE generation_id=$1 AND service_id=$2 AND reader_id=$3 FOR UPDATE`,
			c.Gen, in.ServiceID, readerID).Scan(&l.reader, &l.insertion, &l.card, &l.digest, &l.physician, &l.patient, &l.status)
		if errors.Is(err, pgx.ErrNoRows) {
			outErr = fail(404, "SIM_SERVICE_UNKNOWN", "Niciun serviciu local in asteptare cu acest ID")
			return nil
		}
		if err != nil {
			return err
		}
		var art string
		var created time.Time
		err = tx.QueryRow(ctx, `SELECT artifact,created_sim FROM card_artifacts WHERE generation_id=$1 AND service_id=$2`, c.Gen, in.ServiceID).Scan(&art, &created)
		replay := err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			art, created = randToken("SIMCARD-1.", 24), now
			if _, err := tx.Exec(ctx, `INSERT INTO card_artifacts (generation_id,service_id,artifact,insertion_id,card_alias,digest,physician,patient_alias,created_sim,via)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'reconciliation')`, c.Gen, in.ServiceID, art, l.insertion, l.card, l.digest, l.physician, l.patient, now); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE card_local_services SET status='reconciled', reconciled_sim=COALESCE(reconciled_sim,$3) WHERE generation_id=$1 AND service_id=$2`, c.Gen, in.ServiceID, now); err != nil {
			return err
		}
		out = &SignOut{Simulated: true, Artifact: art, GenerationID: c.Gen, InsertionID: l.insertion, CardAlias: l.card, ServiceID: in.ServiceID, Digest: l.digest,
			IssuedAt: created.In(s.Cfg.Location).Format(time.RFC3339), Via: "reconciliation", Replayed: replay}
		return nil
	})
	if errors.Is(err, store.ErrGenerationChanged) {
		return nil, fail(409, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat")
	}
	if err != nil {
		return nil, internal(err)
	}
	if outErr != nil {
		return nil, outErr
	}
	return out, nil
}

// VerifyIn asks the local verifier whether an artifact belongs to the current data set.
type VerifyIn struct {
	Artifact  string `json:"artifact"`
	ServiceID string `json:"service_id"`
	Digest    string `json:"digest"`
}

// Verify accepts only artifacts produced by the current generation for the same service
// and digest. It is the "local verifier" of spec 13.
func (s *Service) Verify(ctx context.Context, c *Call, in VerifyIn) (map[string]any, *Error) {
	if !reServiceID.MatchString(in.ServiceID) || !reDigest.MatchString(in.Digest) || len(in.Artifact) < 10 || len(in.Artifact) > 128 {
		return nil, fail(400, "SIM_BAD_REQUEST", "artifact, service_id sau digest invalide")
	}
	var art, dg, card string
	err := s.St.Pool.QueryRow(ctx, `SELECT artifact,digest,card_alias FROM card_artifacts WHERE generation_id=$1 AND service_id=$2`, c.Gen, in.ServiceID).Scan(&art, &dg, &card)
	res := map[string]any{"simulated": true, "generation_id": c.Gen, "service_id": in.ServiceID}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		res["valid"], res["reason"] = false, "SIM_ARTIFACT_UNKNOWN"
	case err != nil:
		return nil, internal(err)
	case art != in.Artifact:
		res["valid"], res["reason"] = false, "SIM_ARTIFACT_MISMATCH"
	case dg != in.Digest:
		res["valid"], res["reason"] = false, "SIM_DIGEST_MISMATCH"
	default:
		res["valid"], res["card_alias"] = true, card
	}
	return res, nil
}

// ---------------------------------------------------------------------- pairing

// Pairing is a short token bound to one declared origin.
type Pairing struct {
	Token     string `json:"token,omitempty"`
	Origin    string `json:"origin"`
	ExpiresAt string `json:"expires_at"`
	TTL       int    `json:"ttl_seconds"`
}

// OriginAllowed reports whether origin is a declared local app origin.
func (s *Service) OriginAllowed(origin string) bool {
	for _, o := range s.Cfg.AllowedOrigins {
		if o == origin {
			return true
		}
	}
	return false
}

// HostAllowed reports whether the Host header names this agent.
func (s *Service) HostAllowed(host string) bool {
	for _, h := range s.Cfg.AllowedHosts {
		if h == host {
			return true
		}
	}
	return false
}

// CreatePairing issues a pairing token (shown once) bound to a declared origin.
func (s *Service) CreatePairing(ctx context.Context, gen int64, origin string) (*Pairing, *Error) {
	if !s.OriginAllowed(origin) {
		return nil, fail(422, "SIM_ORIGIN_NOT_DECLARED", "Originea nu este declarata in PIAS_CARD_ALLOWED_ORIGINS").with("declared", s.Cfg.AllowedOrigins)
	}
	token := randToken("sim-pair-", 18)
	exp := time.Now().Add(s.Cfg.PairingTTL)
	err := s.St.WithTx(ctx, func(tx pgx.Tx) error {
		if err := store.RequireActive(ctx, tx, gen); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO card_pairings (generation_id,token_digest,origin,expires_real) VALUES ($1,$2,$3,$4)`, gen, digestOf(token), origin, exp)
		return err
	})
	if err != nil {
		return nil, internal(err)
	}
	return &Pairing{Token: token, Origin: origin, ExpiresAt: exp.UTC().Format(time.RFC3339), TTL: int(s.Cfg.PairingTTL.Seconds())}, nil
}

// CheckPairing verifies that token is live and bound to exactly this origin.
func (s *Service) CheckPairing(ctx context.Context, gen int64, token, origin string) *Error {
	if len(token) < 16 || len(token) > 128 {
		return fail(401, "SIM_PAIRING_INVALID", "Token de imperechere lipsa sau invalid")
	}
	var bound string
	var exp time.Time
	var revoked *time.Time
	err := s.St.Pool.QueryRow(ctx, `SELECT origin,expires_real,revoked_real FROM card_pairings WHERE generation_id=$1 AND token_digest=$2`, gen, digestOf(token)).Scan(&bound, &exp, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(401, "SIM_PAIRING_INVALID", "Token de imperechere lipsa sau invalid")
	}
	if err != nil {
		return internal(err)
	}
	if revoked != nil || time.Now().After(exp) {
		return fail(401, "SIM_PAIRING_EXPIRED", "Token de imperechere expirat sau revocat")
	}
	if bound != origin {
		return fail(403, "SIM_PAIRING_ORIGIN_MISMATCH", "Tokenul de imperechere apartine altei origini")
	}
	return nil
}

// Pairings lists pairings without their tokens.
func (s *Service) Pairings(ctx context.Context, gen int64) ([]map[string]any, *Error) {
	rows, err := s.St.Pool.Query(ctx, `SELECT origin,created_real,expires_real,revoked_real FROM card_pairings WHERE generation_id=$1 ORDER BY created_real DESC LIMIT 50`, gen)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var o string
		var cr, ex time.Time
		var rv *time.Time
		if err := rows.Scan(&o, &cr, &ex, &rv); err != nil {
			return nil, internal(err)
		}
		st := "active"
		if rv != nil {
			st = "revoked"
		} else if time.Now().After(ex) {
			st = "expired"
		}
		out = append(out, map[string]any{"origin": o, "created_at": cr.UTC().Format(time.RFC3339), "expires_at": ex.UTC().Format(time.RFC3339), "status": st})
	}
	return out, nil
}
