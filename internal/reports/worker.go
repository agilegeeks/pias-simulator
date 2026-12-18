package reports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

// simNowSQL computes the active generation's scenario time inside SQL.
const simNowSQL = `(sc.sim_time + CASE WHEN sc.mode='realtime' THEN clock_timestamp()-sc.real_anchor ELSE interval '0' END)`

var ErrLostLease = errors.New("lease pierdut sau generatie schimbata")

type Worker struct {
	ID       string
	St       *store.Store
	Cfg      *config.Config
	Reg      *contracts.Registry
	Rules    func() *rules.Set
	RulesFor func(ctx context.Context, version string) (*rules.Set, error)
	Faults   *faults.Engine
	Log      *slog.Logger
	// Hooks for tests
	OnExit func(code int)
}

type reserved struct {
	JobID     int64
	ReportID  uuid.UUID
	Gen       int64
	Attempts  int
	Cycle     int
	Lease     int
	FileName  string
	Provider  string
	UIC       string
	Snapshot  ReportSnapshot
	RefVer    int
	CatVer    *int
	RuleVer   string
	AttemptID int64
}

// Run polls until ctx is cancelled. Safe to run several instances.
func (w *Worker) Run(ctx context.Context) {
	started := time.Now()
	go w.heartbeat(ctx, started)
	for ctx.Err() == nil {
		job, err := w.reserve(ctx)
		if err != nil {
			w.Log.Error("rezervare esuata", "err", err.Error())
			sleep(ctx, time.Second)
			continue
		}
		if job == nil {
			sleep(ctx, w.Cfg.WorkerPoll)
			continue
		}
		w.process(ctx, job)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func (w *Worker) heartbeat(ctx context.Context, started time.Time) {
	for {
		_, err := w.St.Pool.Exec(ctx, `INSERT INTO worker_heartbeats (worker_id,pid,started_real,beat_real) VALUES ($1,$2,$3,clock_timestamp())
			ON CONFLICT (worker_id) DO UPDATE SET beat_real=clock_timestamp(), pid=EXCLUDED.pid`, w.ID, os.Getpid(), started)
		if err != nil && ctx.Err() == nil {
			w.Log.Warn("heartbeat esuat", "err", err.Error())
		}
		if ctx.Err() != nil {
			return
		}
		sleep(ctx, 2*time.Second)
	}
}

// reserve atomically takes one due job (FOR UPDATE SKIP LOCKED) or reclaims an expired
// lease; the transaction ends before any generation work starts.
func (w *Worker) reserve(ctx context.Context) (*reserved, error) {
	var out *reserved
	err := w.St.WithTx(ctx, func(tx pgx.Tx) error {
		out = nil
		var jobID int64
		var status string
		var attempts, cycle, lease int
		err := tx.QueryRow(ctx, `
			SELECT j.id, j.status, j.attempts, j.cycle, j.lease_version
			FROM report_jobs j
			JOIN generations g ON g.id=j.generation_id AND g.status='active'
			JOIN scenario_clock sc ON sc.generation_id=g.id
			WHERE (j.status IN ('queued','retry_wait') AND j.due_at <= `+simNowSQL+`)
			   OR (j.status='processing' AND j.lease_until < clock_timestamp())
			ORDER BY j.due_at, j.id
			FOR UPDATE OF j SKIP LOCKED LIMIT 1`).Scan(&jobID, &status, &attempts, &cycle, &lease)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status == "processing" {
			// Abandoned attempt: counted, then possibly reclaimed.
			if _, err := tx.Exec(ctx, `UPDATE report_attempts SET outcome='abandoned', finished_real=clock_timestamp() WHERE job_id=$1 AND outcome IS NULL`, jobID); err != nil {
				return err
			}
			if attempts >= w.Cfg.MaxAttempts {
				_, err := tx.Exec(ctx, `UPDATE report_jobs SET status='failed', lease_owner=NULL, lease_until=NULL, last_error='lease abandonat, incercari epuizate' WHERE id=$1`, jobID)
				return err
			}
		}
		attempts++
		lease++
		if _, err := tx.Exec(ctx, `UPDATE report_jobs SET status='processing', attempts=$2, lease_version=$3, lease_owner=$4, lease_until=clock_timestamp()+$5::interval WHERE id=$1`,
			jobID, attempts, lease, w.ID, fmt.Sprintf("%d milliseconds", w.Cfg.LeaseDuration.Milliseconds())); err != nil {
			return err
		}
		var attemptID int64
		if err := tx.QueryRow(ctx, `INSERT INTO report_attempts (job_id,cycle,attempt_no,lease_version,worker_id) VALUES ($1,$2,$3,$4,$5) RETURNING id`, jobID, cycle, attempts, lease, w.ID).Scan(&attemptID); err != nil {
			return err
		}
		r := &reserved{JobID: jobID, Attempts: attempts, Cycle: cycle, Lease: lease, AttemptID: attemptID}
		var snapJSON []byte
		if err := tx.QueryRow(ctx, `SELECT r.id, r.generation_id, r.file_name, r.provider_id, p.uic, r.snapshot, r.ref_version, r.catalogue_version, r.rule_version
			FROM report_jobs j JOIN reports r ON r.id=j.report_id JOIN providers p ON p.generation_id=r.generation_id AND p.id=r.provider_id WHERE j.id=$1`, jobID).
			Scan(&r.ReportID, &r.Gen, &r.FileName, &r.Provider, &r.UIC, &snapJSON, &r.RefVer, &r.CatVer, &r.RuleVer); err != nil {
			return err
		}
		if err := json.Unmarshal(snapJSON, &r.Snapshot); err != nil {
			return err
		}
		out = r
		return nil
	})
	return out, err
}

func (w *Worker) process(ctx context.Context, r *reserved) {
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go w.renew(pctx, r, cancel)

	fb, ref, runErr := w.generate(pctx, r)
	if runErr == nil {
		simNow, _ := w.St.SimNow(ctx, r.Gen)
		ap, err := w.Faults.Apply(ctx, r.Gen, faults.PhaseWorker, faults.MatchCtx{Service: "worker", Operation: "processReport", Provider: r.Provider, FileName: r.FileName}, fmt.Sprintf("job-%d-%d", r.JobID, r.Attempts), &simNow)
		if err != nil {
			runErr = err
		} else if ap != nil {
			switch ap.Effect.Type {
			case "temp_failure":
				runErr = fmt.Errorf("eroare tehnica temporara injectata (%s)", ap.RuleID)
			case "defer":
				w.deferJob(ctx, r, time.Duration(ap.Effect.Seconds)*time.Second)
				return
			case "stop_worker":
				w.Log.Warn("oprire controlata a workerului (defect injectat)", "fault_id", ap.RuleID, "job", r.JobID)
				if w.OnExit != nil {
					w.OnExit(86)
				}
				os.Exit(86)
			}
		}
	}
	if runErr != nil {
		w.fail(ctx, r, runErr)
		return
	}
	if err := w.publish(ctx, r, fb, ref); err != nil {
		if errors.Is(err, ErrLostLease) {
			w.St.Pool.Exec(ctx, `UPDATE report_attempts SET outcome='late_publish_rejected', finished_real=clock_timestamp() WHERE id=$1 AND outcome IS NULL`, r.AttemptID) //nolint:errcheck
			w.Log.Warn("publicare respinsa: lease pierdut", "job", r.JobID)
			return
		}
		w.fail(ctx, r, err)
	}
}

func (w *Worker) renew(ctx context.Context, r *reserved, cancel context.CancelFunc) {
	t := time.NewTicker(w.Cfg.LeaseRenew)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ct, err := w.St.Pool.Exec(ctx, `UPDATE report_jobs SET lease_until=clock_timestamp()+$4::interval WHERE id=$1 AND lease_owner=$2 AND lease_version=$3 AND status='processing'`,
				r.JobID, w.ID, r.Lease, fmt.Sprintf("%d milliseconds", w.Cfg.LeaseDuration.Milliseconds()))
			if err == nil && ct.RowsAffected() == 0 {
				cancel()
				return
			}
		}
	}
}

func (w *Worker) generate(ctx context.Context, r *reserved) (*Feedback, *refdata.Snapshot, error) {
	set := w.Rules()
	if r.RuleVer != set.Version {
		old, err := w.RulesFor(ctx, r.RuleVer)
		if err != nil {
			return nil, nil, err
		}
		set = old
	}
	catID := 0
	if r.CatVer != nil {
		catID = *r.CatVer
	}
	ref, err := refdata.Load(ctx, w.St.Pool, r.Gen, r.RefVer, catID)
	if err != nil {
		return nil, nil, err
	}
	fb := Evaluate(set, r.Snapshot, r.Provider, r.UIC, ref)
	rt := r.Snapshot.Profile
	if rt == "" {
		rt = "MF"
	}
	schema, err := w.Reg.Schema(contracts.Key{Service: "SiuiWS", Operation: "getReportFeedback", ReportType: rt, Direction: "response"})
	if err != nil {
		return nil, nil, err
	}
	if err := schema.Validate(fb.XML); err != nil {
		return nil, nil, fmt.Errorf("feedback propriu invalid: %w", err) // technical error
	}
	return fb, ref, nil
}

// publish atomically stores the artifact, items, outcome and job state if (and only if)
// this worker still owns the current lease version and the generation is still active.
func (w *Worker) publish(ctx context.Context, r *reserved, fb *Feedback, ref *refdata.Snapshot) error {
	name := feedbackName(r.FileName)
	zipBytes, err := BuildZip(name, fb.XML)
	if err != nil {
		return err
	}
	err = w.St.WithTx(ctx, func(tx pgx.Tx) error {
		if err := store.RequireActive(ctx, tx, r.Gen); err != nil {
			return ErrLostLease
		}
		var st string
		err := tx.QueryRow(ctx, `SELECT status FROM report_jobs WHERE id=$1 AND lease_owner=$2 AND lease_version=$3 AND status='processing' AND lease_until > clock_timestamp() FOR UPDATE`, r.JobID, w.ID, r.Lease).Scan(&st)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLostLease
		}
		if err != nil {
			return err
		}
		simNow, err := store.SimNow(ctx, tx, r.Gen)
		if err != nil {
			return err
		}
		artID := uuid.New()
		hash := sha(zipBytes)
		if _, err := tx.Exec(ctx, `INSERT INTO artifacts (id,generation_id,provider_id,kind,sha256,size_bytes,content,created_sim,meta) VALUES ($1,$2,$3,'feedback',$4,$5,$6,$7,$8)`,
			artID, r.Gen, r.Provider, hash, len(zipBytes), zipBytes, simNow, map[string]any{"member": name, "report_id": r.ReportID.String()}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM report_items WHERE report_id=$1`, r.ReportID); err != nil {
			return err
		}
		for _, it := range fb.Items {
			fj, _ := json.Marshal(it.Findings)
			if _, err := tx.Exec(ctx, `INSERT INTO report_items (report_id,path,item_type,app_id,state,findings) VALUES ($1,$2,$3,$4,$5,$6)`, r.ReportID, it.Path, it.Type, it.AppID, it.State, fj); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO report_outcomes (report_id,result,artifact_id,published_sim,rule_version,ref_version) VALUES ($1,$2,$3,$4,$5,$6)`, r.ReportID, fb.Result, artID, simNow, r.RuleVer, r.RefVer); err != nil {
			return err // unique(report_id): exactly one published feedback
		}
		if _, err := tx.Exec(ctx, `UPDATE reports SET result=$2 WHERE id=$1`, r.ReportID, fb.Result); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE report_jobs SET status='ready', lease_owner=NULL, lease_until=NULL, last_error=NULL WHERE id=$1`, r.JobID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE report_attempts SET outcome='ok', finished_real=clock_timestamp() WHERE id=$1`, r.AttemptID); err != nil {
			return err
		}
		return store.Audit(ctx, tx, r.Gen, "", w.ID, "report.published", map[string]any{"report_id": r.ReportID.String(), "result": fb.Result, "attempt": r.Attempts}, &simNow)
	})
	return err
}

// fail applies the retry policy: backoff 2s/10s/30s (simulated), at most MaxAttempts.
func (w *Worker) fail(ctx context.Context, r *reserved, cause error) {
	msg := cause.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	err := w.St.WithTx(ctx, func(tx pgx.Tx) error {
		var st string
		err := tx.QueryRow(ctx, `SELECT status FROM report_jobs WHERE id=$1 AND lease_owner=$2 AND lease_version=$3 AND status='processing' FOR UPDATE`, r.JobID, w.ID, r.Lease).Scan(&st)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		simNow, err := store.SimNow(ctx, tx, r.Gen)
		if err != nil {
			return err
		}
		if r.Attempts >= w.Cfg.MaxAttempts {
			if _, err := tx.Exec(ctx, `UPDATE report_jobs SET status='failed', lease_owner=NULL, lease_until=NULL, last_error=$2 WHERE id=$1`, r.JobID, msg); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE report_attempts SET outcome='temp_failure', error=$2, finished_real=clock_timestamp() WHERE id=$1`, r.AttemptID, msg)
			return err
		}
		due := simNow.Add(w.Cfg.RetryBackoff[min(r.Attempts-1, len(w.Cfg.RetryBackoff)-1)])
		if _, err := tx.Exec(ctx, `UPDATE report_jobs SET status='retry_wait', due_at=$2, lease_owner=NULL, lease_until=NULL, last_error=$3 WHERE id=$1`, r.JobID, due, msg); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE report_attempts SET outcome='temp_failure', error=$2, retry_due_at=$3, finished_real=clock_timestamp() WHERE id=$1`, r.AttemptID, msg, due)
		return err
	})
	if err != nil {
		w.Log.Error("inregistrarea esecului a esuat", "err", err.Error(), "job", r.JobID)
	}
}

func (w *Worker) deferJob(ctx context.Context, r *reserved, d time.Duration) {
	err := w.St.WithTx(ctx, func(tx pgx.Tx) error {
		simNow, err := store.SimNow(ctx, tx, r.Gen)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE report_jobs SET status='queued', due_at=$2, attempts=attempts-1, lease_owner=NULL, lease_until=NULL WHERE id=$1 AND lease_owner=$3 AND lease_version=$4`, r.JobID, simNow.Add(d), w.ID, r.Lease); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE report_attempts SET outcome='deferred', finished_real=clock_timestamp() WHERE id=$1`, r.AttemptID)
		return err
	})
	if err != nil {
		w.Log.Error("amanare esuata", "err", err.Error())
	}
}
