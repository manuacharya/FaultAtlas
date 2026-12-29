package main

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "-role" {
		main()
		return
	}
	os.Exit(m.Run())
}
func TestStoreAndLinks(t *testing.T) {
	d, e := openStore(filepath.Join(t.TempDir(), "data.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	s := Span{Trace: "a", ID: "b", Parent: "c", Service: "order", Peer: "inventory", Kind: "client", MS: 6}
	r := Record{s, Log{Trace: "a", Span: "b"}}
	if e = d.collect([]Record{r, r}); e != nil {
		t.Fatal(e)
	}
	ts := d.traces(0, 5, "", "", true)
	if len(ts) != 1 || len(ts[0].Spans) != 1 || len(ts[0].Logs) != 1 || len(ts[0].Missing) != 3 || topology(ts)[0].Count != 1 {
		t.Fatal(ts)
	}
}
func TestMeter(t *testing.T) {
	m := meter{}
	for i := range 20 {
		m.Active++
		m.finish(float64(i+1), i == 0)
	}
	s := m.snapshot()
	if s.P95 != 19 || s.Median != 10 || s.Rate != 2 || s.ErrorRate != .05 || s.Success != 19 || s.Active != 0 {
		t.Fatal(s)
	}
}
func TestEvidence(t *testing.T) {
	limits := Thresholds{3, 120, .2}
	a := Trace{Code: 503, MS: 210, Spans: []Span{
		{ID: "a", Service: "order", Kind: "server", MS: 209, Status: "error", Code: 503},
		{ID: "b", Parent: "a", Service: "order", Peer: "inventory", Kind: "client", MS: 205, Status: "ok"},
		{ID: "c", Parent: "b", Service: "inventory", Kind: "server", MS: 200, Status: "ok"},
		{ID: "d", Parent: "a", Service: "order", Peer: "payment", Kind: "client", Status: "error", Code: 503},
		{ID: "e", Parent: "d", Service: "payment", Kind: "server", Status: "error", Code: 503}}}
	if investigate([]Trace{a, a}, nil, nil, limits).Category != "" {
		t.Fatal("premature")
	}
	f := investigate([]Trace{a, a, a}, nil, map[string]float64{"inventory": 8}, limits)
	if len(f.Candidates) != 2 || f.Candidates[0].Service != "inventory" || !strings.Contains(f.Summary, "Multiple") {
		t.Fatal(f)
	}
	b := Trace{Missing: []string{"missing server"}}
	if f = investigate([]Trace{b, b, b}, nil, nil, limits); len(f.Candidates) > 0 || f.Incomplete != 3 {
		t.Fatal(f)
	}
	if recovered(Run{Workload: Workload{Total: 1}, Success: 1}, 1, []Stats{{Healthy: true}}) {
		t.Fatal("missing probes")
	}
}
func TestBoundaries(t *testing.T) {
	p := plane{urls: map[string]string{"control": "http://127.0.0.1:8410"}}
	for _, tc := range []struct {
		host, origin, path, body string
		code                     int
	}{
		{"example.org:8410", "", "traffic", "{}", 403}, {"localhost:8410", "http://example.org", "traffic", "{}", 403},
		{"localhost:8410", "", "traffic", `{"Total":-1}`, 400}, {"localhost:8410", "", "fault", `{"Scenario":"offline","Target":"other","Seconds":2}`, 400},
		{"localhost:8410", "", "fault", `{"Scenario":"timeout","Target":"inventory","Seconds":121,"Intensity":700}`, 400},
	} {
		r := httptest.NewRequest("POST", "http://"+tc.host+"/api/"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		p.routes(http.NotFoundHandler()).ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code)
		}
	}
}
func eventually(t *testing.T, fn func() bool) {
	t.Helper()
	for range 100 {
		if fn() {
			return
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatal("timed out")
}
func TestProcesses(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lab.db")
	ln, e := listen(0)
	if e != nil {
		t.Fatal(e)
	}
	base := "http://" + ln.Addr().String()
	var port int
	fmt.Sscanf(base, "http://127.0.0.1:%d", &port)
	ln.Close()
	get := func(path string, out any) bool {
		r, e := client.Get(base + "/api/" + path)
		if e != nil {
			return false
		}
		defer r.Body.Close()
		return r.StatusCode == 200 && json.NewDecoder(r.Body).Decode(out) == nil
	}
	start := func() func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- run(ctx, map[string]int{"control": port}, file, Thresholds{3, 120, .2}) }()
		eventually(t, func() bool { return get("status", &Overview{}) })
		return func() {
			cancel()
			if e := <-done; e != nil {
				t.Error(e)
			}
		}
	}
	stop := start()
	defer func() { stop() }()
	send := func(path string, o any) {
		t.Helper()
		code, b, e := post(context.Background(), base+"/api/"+path, "", o)
		if e != nil || code != 200 {
			t.Fatalf("%s %d %s %v", path, code, b, e)
		}
	}
	status := func() Overview {
		var s Overview
		if !get("status", &s) {
			t.Fatal("status")
		}
		return s
	}
	work := func() {
		send("traffic", Workload{8, 4, 25, 1800, 10})
		eventually(t, func() bool { return status().Run.End > 0 })
	}
	work()
	eventually(t, func() bool { return len(status().Edges) == 3 })
	if status().Run.Complete != 8 {
		t.Fatal(status().Run)
	}
	var list []Trace
	if !get("traces", &list) || len(list) != 8 {
		t.Fatal(list)
	}
	id := list[0].ID
	if !get("traces?id="+id, &list) || len(list[0].Logs) != 7 || len(list[0].Spans) != 7 {
		t.Fatal(list)
	}
	for _, l := range list[0].Logs {
		if l.Trace != id {
			t.Fatal(l)
		}
	}
	send("fault", Fault{"latency", "inventory", 2, 160, 0})
	eventually(t, func() bool { return status().Fault.Scenario == "" })
	for _, tc := range []struct {
		scenario, target string
		value, count     int
	}{
		{"offline", "payment", 0, 1}, {"timeout", "inventory", 600, 1}, {"compound", "inventory", 190, 2},
	} {
		send("fault", Fault{tc.scenario, tc.target, 25, tc.value, 0})
		work()
		eventually(t, func() bool { i := status().Incident; return i != nil && i.Finding.Failed >= 8 })
		i := status().Incident
		f := i.Finding
		if len(f.Candidates) != tc.count || f.Candidates[0].Service != tc.target {
			t.Fatal(f)
		}
		if tc.scenario == "offline" && (f.Incomplete != 8 || status().Run.Complete != 0) {
			t.Fatal(f)
		}
		send("reset", struct{}{})
		if status().Incident == nil || status().Fault.Scenario != "" {
			t.Fatal("unverified resolution")
		}
		send("verify", struct{}{})
		eventually(t, func() bool { return status().Incident == nil })
		var report struct {
			Incident Incident
			Evidence map[string]Trace
		}
		if !get(fmt.Sprint("report/", i.ID), &report) || report.Incident.Verified != 12 || report.Incident.Status != "Resolved" || report.Incident.Finding.Failed != f.Failed || len(report.Evidence) == 0 {
			t.Fatal(report.Incident)
		}
	}
	stop()
	stop = start()
	var archive []Incident
	if !get("incidents", &archive) || len(archive) != 3 || archive[0].Status != "Resolved" {
		t.Fatal(archive)
	}
}

func TestRemoteParentAndCancellation(t *testing.T) {
	svc := service{targets: map[string]string{}}
	svc.Name = "inventory"
	collect := &exporter{name: "inventory", queue: make(chan Record, 1)}
	provider := sdk.NewTracerProvider(sdk.WithSpanProcessor(collect))
	svc.tracer = provider.Tracer("faultatlas/test")
	svc.fault.Store(&injection{"latency", now() + 1e6, 300})
	r := httptest.NewRequest("POST", "/orders", strings.NewReader(`{"SKU":5,"Quantity":1,"Ticket":2}`))
	const tid = "4bf92f3577b34da6a3ce929d0e0e4736"
	r.Header.Set("Traceparent", "00-"+tid+"-00f067aa0ba902b7-01")
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	w := httptest.NewRecorder()
	svc.orders(w, r.WithContext(ctx))
	select {
	case rec := <-collect.queue:
		if rec.Span.Parent != "00f067aa0ba902b7" || rec.Span.Trace != tid || rec.Log.Error != "canceled" || w.Code != 499 {
			t.Fatal(rec)
		}
	default:
		t.Fatal("no telemetry")
	}
	m := httptest.NewRecorder()
	metrics(m, []Stats{svc.snapshot()})
	if !strings.Contains(m.Body.String(), `faultatlas_failed_total{service="inventory"} 1`) {
		t.Fatal(m.Body)
	}
}

func TestSuccessMissingBranch(t *testing.T) {
	tr := Trace{Spans: []Span{{ID: "a", Service: "gateway", Kind: "server", Code: 200}}}
	tr.link()
	if len(tr.Missing) != 3 {
		t.Fatal(tr)
	}
}
