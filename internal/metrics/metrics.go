// Package metrics offers a tiny Prometheus text-format registry with bounded label sets.
// No patient, report or trace identifiers are ever used as labels.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

type counterKey struct{ a, b, c string }

type Registry struct {
	mu        sync.Mutex
	soapReqs  map[counterKey]*atomic.Int64
	hist      map[counterKey]*hist
	faultHits atomic.Int64
	buckets   []float64
}

type hist struct {
	counts []atomic.Int64
	sum    atomic.Int64 // microseconds
	n      atomic.Int64
}

func New() *Registry {
	return &Registry{soapReqs: map[counterKey]*atomic.Int64{}, hist: map[counterKey]*hist{},
		buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}}
}

// ObserveSOAP records one SOAP request. outcome is one of a closed set of values.
func (r *Registry) ObserveSOAP(service, operation, outcome string, seconds float64) {
	r.mu.Lock()
	k := counterKey{service, operation, outcome}
	c := r.soapReqs[k]
	if c == nil {
		c = new(atomic.Int64)
		r.soapReqs[k] = c
	}
	hk := counterKey{service, operation, ""}
	h := r.hist[hk]
	if h == nil {
		h = &hist{counts: make([]atomic.Int64, len(r.buckets)+1)}
		r.hist[hk] = h
	}
	r.mu.Unlock()
	c.Add(1)
	i := sort.SearchFloat64s(r.buckets, seconds)
	h.counts[i].Add(1)
	h.sum.Add(int64(seconds * 1e6))
	h.n.Add(1)
}

func (r *Registry) FaultHit() { r.faultHits.Add(1) }

type Gauges struct {
	JobsPending     int64
	Retries         int64
	ReportsByResult map[string]int64
	HeartbeatAge    float64
	ExternalDials   int64
	FaultHits       int64
}

func esc(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

// Write renders the exposition format.
func (r *Registry) Write(w io.Writer, g Gauges) {
	r.mu.Lock()
	var ks []counterKey
	for k := range r.soapReqs {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool {
		return fmt.Sprint(ks[i]) < fmt.Sprint(ks[j])
	})
	fmt.Fprintln(w, "# HELP pias_soap_requests_total Cereri SOAP pe serviciu, operatie si rezultat")
	fmt.Fprintln(w, "# TYPE pias_soap_requests_total counter")
	for _, k := range ks {
		fmt.Fprintf(w, "pias_soap_requests_total{service=\"%s\",operation=\"%s\",outcome=\"%s\"} %d\n", esc(k.a), esc(k.b), esc(k.c), r.soapReqs[k].Load())
	}
	var hk []counterKey
	for k := range r.hist {
		hk = append(hk, k)
	}
	sort.Slice(hk, func(i, j int) bool { return fmt.Sprint(hk[i]) < fmt.Sprint(hk[j]) })
	fmt.Fprintln(w, "# HELP pias_soap_duration_seconds Durata cererilor SOAP")
	fmt.Fprintln(w, "# TYPE pias_soap_duration_seconds histogram")
	for _, k := range hk {
		h := r.hist[k]
		var cum int64
		for i, b := range r.buckets {
			cum += h.counts[i].Load()
			fmt.Fprintf(w, "pias_soap_duration_seconds_bucket{service=\"%s\",operation=\"%s\",le=\"%g\"} %d\n", esc(k.a), esc(k.b), b, cum)
		}
		cum += h.counts[len(r.buckets)].Load()
		fmt.Fprintf(w, "pias_soap_duration_seconds_bucket{service=\"%s\",operation=\"%s\",le=\"+Inf\"} %d\n", esc(k.a), esc(k.b), cum)
		fmt.Fprintf(w, "pias_soap_duration_seconds_sum{service=\"%s\",operation=\"%s\"} %g\n", esc(k.a), esc(k.b), float64(h.sum.Load())/1e6)
		fmt.Fprintf(w, "pias_soap_duration_seconds_count{service=\"%s\",operation=\"%s\"} %d\n", esc(k.a), esc(k.b), h.n.Load())
	}
	r.mu.Unlock()
	fmt.Fprintln(w, "# HELP pias_reports_total Rapoarte pe rezultat (derivat din baza de date)")
	fmt.Fprintln(w, "# TYPE pias_reports_total gauge")
	for _, res := range []string{"pending", "accepted", "partial", "rejected"} {
		fmt.Fprintf(w, "pias_reports_total{result=\"%s\"} %d\n", res, g.ReportsByResult[res])
	}
	fmt.Fprintln(w, "# TYPE pias_jobs_pending gauge")
	fmt.Fprintf(w, "pias_jobs_pending %d\n", g.JobsPending)
	fmt.Fprintln(w, "# TYPE pias_job_retries_total gauge")
	fmt.Fprintf(w, "pias_job_retries_total %d\n", g.Retries)
	fmt.Fprintln(w, "# TYPE pias_fault_hits_total gauge")
	fmt.Fprintf(w, "pias_fault_hits_total %d\n", g.FaultHits)
	fmt.Fprintln(w, "# TYPE pias_worker_heartbeat_age_seconds gauge")
	fmt.Fprintf(w, "pias_worker_heartbeat_age_seconds %g\n", g.HeartbeatAge)
	fmt.Fprintln(w, "# TYPE pias_external_requests_total counter")
	fmt.Fprintf(w, "pias_external_requests_total %d\n", g.ExternalDials)
}
