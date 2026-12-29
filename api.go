package main

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

type Overview struct {
	Services  []Stats
	Edges     []Edge
	Trend     []Sample
	Incident  *Incident
	Run       *Run
	Fault     Fault
	Reference map[string]float64
	Limits    Thresholds
	Actions   []Event
}

func (p *plane) routes(assets http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", assets)
	mux.HandleFunc("POST /internal/collect", func(w http.ResponseWriter, r *http.Request) {
		var batch []Record
		if r.Header.Get("X-FaultAtlas") != p.token || !decode(r, &batch) || len(batch) > 128 {
			fail(w, 403, "invalid batch")
			return
		}
		if e := p.db.collect(batch); e != nil {
			fail(w, 500, "storage error")
			return
		}
		respond(w, 200, true)
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) { p.Lock(); defer p.Unlock(); metrics(w, p.stats) })
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		p.Lock()
		b := encode(Overview{p.stats, p.edges, p.trend, p.incident, p.run, p.fault, p.reference, p.limits, history[Event](p.db, "action", 10, 0)})
		p.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	})
	mux.HandleFunc("GET /api/traces", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		id, svc, status := q.Get("id"), q.Get("service"), q.Get("status")
		if len(id) > 32 || strings.Trim(id, "0123456789abcdef") != "" || svc != "" && !slices.Contains(roles, svc) || !slices.Contains([]string{"", "ok", "error", "incomplete", "slow"}, status) {
			fail(w, 400, "invalid trace filter")
			return
		}
		n := 250
		if len(id) == 32 {
			n = 1
		}
		ts := p.db.traces(0, n, id, svc, n == 1)
		list := []Trace{}
		for _, t := range ts {
			if status == "error" && t.Code < 400 || status == "ok" && t.Code != 200 || status == "incomplete" && len(t.Missing) == 0 || status == "slow" && t.MS < p.limits.Latency {
				continue
			}
			if n > 1 {
				t.Spans = nil
			}
			list = append(list, t)
			if len(list) == 80 {
				break
			}
		}
		respond(w, 200, list)
	})
	mux.HandleFunc("GET /api/incidents", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, history[Incident](p.db, "incident", 100, 0))
	})
	mux.HandleFunc("GET /api/runs", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, history[Run](p.db, "run", 100, 0)) })
	mux.HandleFunc("GET /api/report/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id <= 0 {
			fail(w, 400, "invalid incident")
			return
		}
		items := history[Incident](p.db, "incident", 1, id)
		if len(items) == 0 {
			fail(w, 404, "incident not found")
			return
		}
		i := items[0]
		traces := map[string]Trace{}
		ids := map[string]bool{}
		for _, ev := range i.Finding.Events {
			ids[ev.Trace] = true
		}
		for _, c := range i.Finding.Candidates {
			ids[c.Trace] = true
		}
		delete(ids, "")
		var expired []string
		for id := range ids {
			if ts := p.db.traces(0, 1, id, "", true); len(ts) > 0 {
				traces[id] = ts[0]
			} else {
				expired = append(expired, id)
			}
		}
		at := now()
		if e := p.db.put("report", at, map[string]any{"Incident": id, "Status": i.Status}); e != nil {
			fail(w, 500, "cannot record export")
			return
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=FaultAtlas-%d.json", id))
		respond(w, 200, map[string]any{"Product": "FaultAtlas " + version, "Exported": at, "Incident": i, "Evidence": traces, "UnavailableTraces": expired, "Recommendation": "Clear faults, restore managed services and verify with fresh traffic."})
	})
	mux.HandleFunc("POST /api/{action}", func(w http.ResponseWriter, r *http.Request) {
		p.Lock()
		defer p.Unlock()
		running := p.run != nil && p.run.End == 0
		action := r.PathValue("action")
		if running && action != "reset" && (p.run.Kind == "Recovery" || action != "fault") {
			fail(w, 409, "Wait for traffic to finish")
			return
		}
		var e error
		switch action {
		case "traffic":
			var cfg Workload
			if !decode(r, &cfg) || !cfg.valid() {
				fail(w, 400, "invalid workload")
				return
			}
			p.start(cfg, "Traffic")
		case "fault":
			var f Fault
			if !decode(r, &f) || !validFault(f) {
				fail(w, 400, "invalid scenario, target or intensity")
				return
			}
			e = p.apply(f)
		case "reset", "verify":
			if !decode(r, &struct{}{}) {
				fail(w, 400, "expected empty object")
				return
			}
			if action == "verify" && p.incident == nil {
				fail(w, 409, "no active incident")
				return
			}
			e = p.clear()
			if e == nil {
				p.action("Controls reset • managed services restored")
				if p.incident != nil {
					i := p.incident
					i.event("Recovery action • reset and restore")
					if action == "verify" {
						i.transition("Monitoring recovery")
						p.start(Workload{12, 3, 12, 1500, 17}, "Recovery")
					}
					p.save("incident", i.ID, i)
				}
			}
		default:
			fail(w, 404, "unknown action")
			return
		}
		if e != nil {
			fail(w, 503, e.Error())
			return
		}
		respond(w, 200, true)
	})
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "unknown API route") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, _ := net.SplitHostPort(r.Host)
		origin := r.Header.Get("Origin")
		if (host != "localhost" && host != "127.0.0.1") || !strings.HasSuffix(p.urls["control"], ":"+port) || origin != "" && origin != "http://"+r.Host || r.Method == "POST" && strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
			fail(w, 403, "local JSON requests only")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	})
}
