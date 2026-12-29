package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var roles = []string{"gateway", "order", "inventory", "payment"}
var client = &http.Client{Transport: &http.Transport{MaxConnsPerHost: 56, MaxIdleConnsPerHost: 16, IdleConnTimeout: 15 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func now() int64          { return time.Now().UnixMicro() }
func encode(v any) []byte { b, _ := json.Marshal(v); return b }
func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(encode(v))
}
func fail(w http.ResponseWriter, code int, msg string) {
	respond(w, code, map[string]string{"error": msg})
}
func decode(r *http.Request, v any) bool {
	d := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(&struct{}{}) == io.EOF
}
func post(ctx context.Context, url, token string, v any) (int, []byte, error) {
	req, e := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(encode(v)))
	if e != nil {
		return 0, nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-FaultAtlas", token)
	}
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(req.Header))
	res, e := client.Do(req)
	if e != nil {
		return 0, nil, e
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, b, e
}

type Span struct {
	Trace, ID, Parent, Service, Op, Kind, Status, Error, Peer string
	Start, End                                                int64
	MS                                                        float64
	Code                                                      int
}
type Log struct {
	Time                                               int64
	Severity, Service, Message, Trace, Span, Op, Error string
}
type Record struct {
	Span Span
	Log  Log
}
type exporter struct {
	name, url, token string
	queue            chan Record
	dropped          atomic.Int64
	stop, done       chan struct{}
}

func (x *exporter) OnStart(context.Context, sdk.ReadWriteSpan) {}
func (x *exporter) ForceFlush(context.Context) error           { return nil }
func (x *exporter) Shutdown(ctx context.Context) error {
	close(x.stop)
	select {
	case <-x.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (x *exporter) OnEnd(s sdk.ReadOnlySpan) {
	c := s.SpanContext()
	p := Span{Trace: c.TraceID().String(), ID: c.SpanID().String(), Service: x.name, Kind: s.SpanKind().String(), Op: s.Name(), Start: s.StartTime().UnixMicro(), End: s.EndTime().UnixMicro(), MS: float64(s.EndTime().Sub(s.StartTime())) / 1e6, Status: "ok"}
	if s.Parent().IsValid() {
		p.Parent = s.Parent().SpanID().String()
	}
	for _, a := range s.Attributes() {
		switch a.Key {
		case "peer":
			p.Peer = a.Value.AsString()
		case "http.response.status_code":
			p.Code = int(a.Value.AsInt64())
		case "error.type":
			p.Error = a.Value.AsString()
		}
	}
	l := Log{p.End, "INFO", x.name, fmt.Sprintf("%s completed (HTTP %d)", p.Op, p.Code), p.Trace, p.ID, p.Op, p.Error}
	if s.Status().Code == codes.Error {
		p.Status = "error"
		l.Severity = "ERROR"
		l.Message = fmt.Sprintf("%s failed (%d)", p.Op, p.Code)
	}
	select {
	case x.queue <- Record{p, l}:
	default:
		x.dropped.Add(1)
	}
}
func (x *exporter) loop() {
	defer close(x.done)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		exit := false
		select {
		case <-tick.C:
		case <-x.stop:
			exit = true
		}
		for len(x.queue) > 0 {
			batch := make([]Record, min(len(x.queue), 128))
			for i := range batch {
				batch[i] = <-x.queue
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			code, _, err := post(ctx, x.url+"/internal/collect", x.token, batch)
			cancel()
			if err != nil || code != 200 {
				x.dropped.Add(int64(len(batch)))
			}
		}
		if exit {
			return
		}
	}
}

type observation struct {
	At     int64
	MS     float64
	Failed bool
}
type Stats struct {
	Name                                                        string
	Healthy                                                     bool
	Active, Total, Success, Failed, Downstream, Dropped, Window int64
	Rate, ErrorRate, Median, P95                                float64
}
type meter struct {
	sync.Mutex
	Stats
	samples []observation
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	return values[int(math.Ceil(p*float64(len(values))))-1]
}
func (m *meter) finish(ms float64, bad bool) {
	m.Lock()
	defer m.Unlock()
	m.Active--
	m.Total++
	if bad {
		m.Failed++
	} else {
		m.Success++
	}
	m.samples = append(m.samples, observation{now(), ms, bad})
	if len(m.samples) > 4096 {
		m.samples = m.samples[1:]
	}
}
func (m *meter) snapshot() Stats {
	m.Lock()
	defer m.Unlock()
	s := m.Stats
	s.Healthy = true
	var v []float64
	var bad float64
	cut := now() - 10e6
	for _, o := range m.samples {
		if o.At >= cut {
			v = append(v, o.MS)
			if o.Failed {
				bad++
			}
		}
	}
	s.Window = int64(len(v))
	s.Rate = float64(s.Window) / 10
	s.ErrorRate = bad / float64(max(1, s.Window))
	s.Median = percentile(v, .5)
	s.P95 = percentile(v, .95)
	return s
}
func metrics(w http.ResponseWriter, all []Stats) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, s := range all {
		up := 0
		if s.Healthy {
			up = 1
		}
		for k, v := range map[string]any{"up": up, "requests_total": s.Total, "success_total": s.Success, "failed_total": s.Failed, "active": s.Active, "requests_per_second": s.Rate, "error_ratio": s.ErrorRate, "median_ms": s.Median, "p95_ms": s.P95, "downstream_failures_total": s.Downstream, "dropped_total": s.Dropped} {
			fmt.Fprintf(w, "faultatlas_%s{service=%q} %v\n", k, s.Name, v)
		}
	}
}

type Order struct{ SKU, Quantity, Ticket int }
type Result struct{ Error, Trace string }
type injection struct {
	Mode  string
	Until int64
	Value int
}
type service struct {
	meter
	tracer  trace.Tracer
	targets map[string]string
	fault   atomic.Pointer[injection]
}

func end(s trace.Span, code int, reason string) {
	s.SetAttributes(attribute.Int("http.response.status_code", code))
	if reason != "" {
		s.SetStatus(codes.Error, reason)
		s.SetAttributes(attribute.String("error.type", reason))
	} else {
		s.SetStatus(codes.Ok, "")
	}
	s.End()
}
func (s *service) call(ctx context.Context, to string, o Order) (int, string) {
	limit := 400 * time.Millisecond
	if to == "order" {
		limit = time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ctx, span := s.tracer.Start(ctx, "POST "+to, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attribute.String("peer", to)))
	code, b, err := post(ctx, s.targets[to]+"/orders", "", o)
	var res Result
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		code, res.Error = 504, "timeout"
	case ctx.Err() != nil:
		code, res.Error = 499, "canceled"
	case err != nil:
		code, res.Error = 503, "connection"
	case json.Unmarshal(b, &res) != nil:
		code, res.Error = 502, "protocol"
	}
	if code >= 400 {
		s.Lock()
		s.Downstream++
		s.Unlock()
	}
	reason := res.Error
	if err == nil && (reason == "connection" || reason == "timeout") {
		reason = "downstream_" + reason
	}
	end(span, code, reason)
	return code, res.Error
}
func (s *service) process(ctx context.Context, o Order) (int, string) {
	if s.Name == "gateway" {
		return s.call(ctx, "order", o)
	}
	if o.SKU < 1 || o.SKU > 20 || o.Quantity < 1 || o.Ticket < 1 {
		return 400, "invalid_order"
	}
	if s.Name == "order" {
		if c, e := s.call(ctx, "inventory", o); c != 200 {
			return c, e
		}
		return s.call(ctx, "payment", o)
	}
	wait := 2 + o.Ticket%6
	f := s.fault.Load()
	if f != nil && now() < f.Until {
		if f.Mode == "latency" {
			wait += f.Value
		}
		if f.Mode == "failure" && (o.Ticket*37%100) < f.Value {
			return 503, "unavailable"
		}
	}
	select {
	case <-ctx.Done():
		return 499, "canceled"
	case <-time.After(time.Duration(wait) * time.Millisecond):
	}
	if s.Name == "inventory" && o.Quantity > 10+o.SKU%7 {
		return 409, "out_of_stock"
	}
	if s.Name == "payment" && o.Quantity > 150/o.SKU {
		return 402, "declined"
	}
	return 200, ""
}
func (s *service) orders(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	s.Lock()
	s.Active++
	s.Unlock()
	ctx := propagation.TraceContext{}.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	ctx, span := s.tracer.Start(ctx, s.Name+" /orders", trace.WithSpanKind(trace.SpanKindServer))
	var o Order
	code, reason := 400, "invalid_json"
	if decode(r, &o) {
		code, reason = s.process(ctx, o)
	}
	id := span.SpanContext().TraceID().String()
	w.Header().Set("X-Trace-ID", id)
	respond(w, code, Result{reason, id})
	end(span, code, reason)
	s.finish(float64(time.Since(started))/1e6, code >= 400)
}
func runService(ctx context.Context, role string) error {
	var urls map[string]string
	if e := json.Unmarshal([]byte(os.Getenv("FAULTATLAS_URLS")), &urls); e != nil {
		return e
	}
	token := os.Getenv("FAULTATLAS_KEY")
	if token == "" {
		return errors.New("missing supervisor")
	}
	file := os.NewFile(3, "listener")
	ln, e := net.FileListener(file)
	file.Close()
	if e != nil {
		return e
	}
	x := &exporter{role, urls["control"], token, make(chan Record, 2048), atomic.Int64{}, make(chan struct{}), make(chan struct{})}
	go x.loop()
	provider := sdk.NewTracerProvider(sdk.WithSampler(sdk.AlwaysSample()), sdk.WithSpanProcessor(x))
	defer provider.Shutdown(context.Background())
	s := service{tracer: provider.Tracer("faultatlas/" + role), targets: urls}
	s.Name = role
	mux := http.NewServeMux()
	mux.HandleFunc("POST /orders", s.orders)
	snapshot := func() Stats { v := s.snapshot(); v.Dropped = x.dropped.Load(); return v }
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, snapshot()) })
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) { metrics(w, []Stats{snapshot()}) })
	mux.HandleFunc("POST /internal/fault", func(w http.ResponseWriter, r *http.Request) {
		var f injection
		if r.Header.Get("X-FaultAtlas") != token || !decode(r, &f) || f.Until > now()+120e6 || f.Value < 0 || f.Value > 900 || (f.Mode != "" && f.Mode != "latency" && f.Mode != "failure") {
			fail(w, 403, "invalid control")
			return
		}
		s.fault.Store(&f)
		respond(w, 200, true)
	})
	return serve(ctx, ln, mux)
}
