package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"
)

func readStats(r *http.Response, s *Stats) bool {
	return r.StatusCode == 200 && json.NewDecoder(r.Body).Decode(s) == nil
}

type Fault struct {
	Scenario, Target   string
	Seconds, Intensity int
	Until              int64
}

func (p *plane) inject(target string, f injection) error {
	ctx, cancel := context.WithTimeout(p.ctx, time.Second)
	defer cancel()
	code, _, e := post(ctx, p.urls[target]+"/internal/fault", p.token, f)
	if e != nil || code != 200 {
		return fmt.Errorf("cannot reach %s", target)
	}
	return nil
}
func (p *plane) save(kind string, id int64, v any) {
	if e := p.db.put(kind, id, v); e != nil {
		log.Printf("persist %s: %v", kind, e)
	}
}
func (p *plane) action(msg string) { at := now(); p.save("action", at, Event{at, msg, ""}) }
func (p *plane) clear() error {
	if e := p.restore(); e != nil {
		return e
	}
	var err error
	for _, r := range []string{"inventory", "payment"} {
		err = errors.Join(err, p.inject(r, injection{}))
	}
	if err == nil {
		p.fault = Fault{}
	}
	return err
}
func validFault(f Fault) bool {
	if f.Until != 0 || f.Seconds < 2 || f.Seconds > 120 {
		return false
	}
	switch f.Scenario {
	case "baseline":
		return f.Target == "" && f.Intensity == 0
	case "latency", "compound":
		return f.Target == "inventory" && f.Intensity >= 50 && f.Intensity <= 350
	case "failure":
		return f.Target == "payment" && f.Intensity >= 1 && f.Intensity <= 100
	case "timeout":
		return f.Target == "inventory" && f.Intensity >= 500 && f.Intensity <= 900
	case "offline":
		return (f.Target == "inventory" || f.Target == "payment") && f.Intensity == 0
	}
	return false
}
func (p *plane) apply(f Fault) error {
	if e := p.clear(); e != nil {
		return e
	}
	f.Until = now() + int64(f.Seconds)*1e6
	var err error
	switch f.Scenario {
	case "baseline":
		p.action("Healthy baseline selected")
		return nil
	case "offline":
		p.stop(f.Target)
	case "failure":
		err = p.inject("payment", injection{"failure", f.Until, f.Intensity})
	case "timeout", "latency", "compound":
		err = p.inject("inventory", injection{"latency", f.Until, f.Intensity})
		if err == nil && f.Scenario == "compound" {
			err = p.inject("payment", injection{"failure", f.Until, 100})
		}
	}
	if err != nil {
		p.clear()
		return err
	}
	p.fault = f
	p.action("Applied " + f.Scenario + " • " + f.Target)
	return nil
}

type Incident struct {
	ID             int64
	Status         string
	Finding        Finding
	Events         []Event
	Recovery       *Run
	VerificationMS float64
	Verified       int
	Health         []Stats
	Limits         Thresholds
}

func (i *Incident) event(text string) {
	i.Events = append(i.Events, Event{now(), text, ""})
	if len(i.Events) > 64 {
		i.Events = append(i.Events[:4], i.Events[5:]...)
	}
}
func (i *Incident) transition(status string) { i.Status = status; i.event(status) }
func (p *plane) observe() {
	p.Lock()
	defer p.Unlock()
	at := now()
	if p.fault.Until != 0 && p.fault.Until <= at {
		if p.clear() == nil {
			p.action("Fault expired • controls cleared")
		}
	}
	p.stats = nil
	for _, role := range roles {
		s := p.probe(role)
		p.stats = append(p.stats, s)
		if !s.Healthy {
			p.down[role]++
		} else {
			p.down[role] = 0
		}
	}
	sample := Sample{at, p.stats}
	p.save("observation", at, sample)
	p.trend = append(p.trend, sample)
	if len(p.trend) > 60 {
		p.trend = p.trend[1:]
	}
	if at >= p.nextTrim {
		p.nextTrim = at + 10e6
		p.db.trim()
	}
	ts := p.db.traces(at-60e6, 240, "", "", false)
	p.edges = topology(ts)
	settled := ts[:0]
	for _, t := range ts {
		if t.Start >= max(at-15e6, p.floor) && t.End < at-250000 {
			settled = append(settled, t)
		}
	}
	f := investigate(settled, p.down, p.reference, p.limits)
	if f.Category == "" || p.incident != nil && p.incident.Status == "Monitoring recovery" {
		return
	}
	if p.incident == nil {
		p.incident = &Incident{ID: at, Limits: p.limits}
		p.incident.transition("Detected")
		p.incident.transition("Investigating")
	}
	i := p.incident
	// Keep the most informative window, even after symptoms subside.
	old := i.Finding
	if old.Category != "" && (len(old.Candidates) > len(f.Candidates) || len(old.Candidates) == len(f.Candidates) && old.Failed+old.Slow+old.Incomplete > f.Failed+f.Slow+f.Incomplete) {
		return
	}
	i.Finding = f
	status := "Cause identified"
	if len(f.Candidates) != 1 {
		status = "Insufficient evidence"
	}
	if i.Status != status {
		i.transition(status)
		i.event(f.Summary)
	}
	p.save("incident", i.ID, i)
}

type Workload struct{ Total, Clients, Rate, Timeout, Seed int }

func (w Workload) valid() bool {
	return w.Total > 0 && w.Total <= 1000 && w.Clients >= 1 && w.Clients <= 50 && w.Rate >= 1 && w.Rate <= 150 && w.Timeout >= 100 && w.Timeout <= 3000 && w.Seed >= 0 && w.Seed <= 1e9
}

type Run struct {
	Workload
	Start, End                                                int64
	Kind                                                      string
	Attempted, Success, Failed, Timeouts, Collected, Complete int
	Throughput, Median, P95                                   float64
}
type outcome struct {
	ms          float64
	id          string
	ok, timeout bool
}

func (p *plane) start(w Workload, kind string) {
	r := &Run{Workload: w, Kind: kind, Start: now()}
	p.run = r
	p.workers.Add(1)
	go func() {
		defer p.workers.Done()
		jobs := make(chan Order)
		results := make(chan outcome, w.Clients)
		var wg sync.WaitGroup
		for range w.Clients {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for o := range jobs {
					start := time.Now()
					ctx, cancel := context.WithTimeout(p.ctx, time.Duration(w.Timeout)*time.Millisecond)
					code, b, err := post(ctx, p.urls["gateway"]+"/orders", "", o)
					timeout := errors.Is(ctx.Err(), context.DeadlineExceeded) || code == 504
					cancel()
					var res Result
					json.Unmarshal(b, &res)
					results <- outcome{float64(time.Since(start)) / 1e6, res.Trace, err == nil && code == 200, timeout}
				}
			}()
		}
		go func() {
			rng := rand.New(rand.NewPCG(uint64(w.Seed), 42))
			ticker := time.NewTicker(time.Second / time.Duration(w.Rate))
			defer ticker.Stop()
			defer func() { close(jobs); wg.Wait(); close(results) }()
			for j := range w.Total {
				select {
				case <-p.ctx.Done():
					return
				case <-ticker.C:
				}
				o := Order{1 + rng.IntN(20), 1 + rng.IntN(5), 1 + j + w.Seed}
				select {
				case jobs <- o:
				case <-p.ctx.Done():
					return
				}
			}
		}()
		var values []float64
		ids := map[string]bool{}
		for out := range results {
			values = append(values, out.ms)
			ids[out.id] = true
			p.Lock()
			r.Attempted++
			if out.ok {
				r.Success++
			} else {
				r.Failed++
			}
			if out.timeout {
				r.Timeouts++
			}
			r.Throughput = float64(r.Attempted) * 1e6 / float64(max(1, now()-r.Start))
			p.Unlock()
		}
		end := now()
		var matched []Trace
		for range 15 {
			time.Sleep(80 * time.Millisecond)
			matched = nil
			count := 0
			for _, t := range p.db.traces(r.Start, 1200, "", "", false) {
				if ids[t.ID] {
					matched = append(matched, t)
					if len(t.Missing) == 0 {
						count++
					}
				}
			}
			if count == w.Total || len(matched) == w.Total && len(matched) > 0 && matched[0].End < now()-250000 || p.ctx.Err() != nil {
				break
			}
		}
		p.Lock()
		defer p.Unlock()
		r.Median = percentile(values, .5)
		r.P95 = percentile(values, .95)
		r.End = end
		r.Collected = len(matched)
		good := 0
		for _, t := range matched {
			if len(t.Missing) == 0 {
				r.Complete++
				if t.Code == 200 && t.MS < p.limits.Latency && len(t.Spans) == 7 {
					good++
				}
			}
		}
		if kind == "Traffic" && p.incident == nil && good == r.Total && good >= p.limits.Minimum {
			p.reference = baseline(matched)
			p.save("reference", 1, p.reference)
		}
		p.save("run", r.Start, r)
		if kind == "Recovery" && p.incident != nil {
			i := p.incident
			i.Recovery = r
			i.Health = nil
			i.Verified = good
			for _, role := range roles {
				i.Health = append(i.Health, p.probe(role))
			}
			i.VerificationMS = float64(now()-r.Start) / 1000
			if recovered(*r, good, i.Health) {
				i.event(fmt.Sprintf("%d complete healthy traces • all probes passed", good))
				i.transition("Resolved")
				p.incident = nil
				p.floor = now()
			} else {
				i.transition("Insufficient evidence")
				i.event("Verification failed • review probes and traces")
			}
			p.save("incident", i.ID, i)
		}
	}()
}
func recovered(r Run, good int, h []Stats) bool {
	return r.Total > 0 && r.Success == r.Total && good == r.Total && len(h) == len(roles) && !slices.ContainsFunc(h, func(s Stats) bool { return !s.Healthy })
}
