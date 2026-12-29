package main

import (
	"fmt"
	"sort"
	"strings"
)

type Trace struct {
	ID         string
	Start, End int64
	MS         float64
	Code       int
	Error      string
	Missing    []string
	Spans      []Span
	Logs       []Log
}

func (t *Trace) link() {
	sort.Slice(t.Spans, func(i, j int) bool { return t.Spans[i].Start < t.Spans[j].Start })
	ids := map[string]Span{}
	child := map[string]bool{}
	t.Start = t.Spans[0].Start
	for _, s := range t.Spans {
		ids[s.ID] = s
		child[s.Parent] = true
		t.End = max(t.End, s.End)
		if s.Service == "gateway" && s.Kind == "server" {
			t.Code = s.Code
			t.Error = s.Error
			t.MS = s.MS
		}
	}
	// A successful checkout must contain both complete dependency branches.
	// Checking this invariant also catches a lost client/server pair.
	if t.Code == 200 {
		seen := map[string]bool{}
		for _, s := range t.Spans {
			if s.Kind == "server" {
				seen[s.Service] = true
			}
		}
		for _, r := range roles {
			if !seen[r] {
				t.Missing = append(t.Missing, "absent "+r+" operation")
			}
		}
	}
	if t.Code == 0 {
		t.Missing = append(t.Missing, "gateway response")
		t.MS = float64(t.End-t.Start) / 1000
	}
	for _, s := range t.Spans {
		if s.Kind == "server" && s.Service == "gateway" {
			continue
		}
		p, ok := ids[s.Parent]
		if !ok || p.Kind == s.Kind || s.Kind == "server" && p.Peer != s.Service || s.Kind == "client" && p.Service != s.Service {
			t.Missing = append(t.Missing, "parent of "+s.Op)
		}
		if s.Kind == "client" && !child[s.ID] {
			t.Missing = append(t.Missing, s.Peer+" server span")
		}
	}
}

type Edge struct {
	From, To      string
	Count, Failed int
	MS            float64
}

func topology(ts []Trace) []Edge {
	edges := map[string]*Edge{}
	for _, t := range ts {
		for _, s := range t.Spans {
			if s.Kind != "client" {
				continue
			}
			k := s.Service + "/" + s.Peer
			if edges[k] == nil {
				edges[k] = &Edge{From: s.Service, To: s.Peer}
			}
			e := edges[k]
			e.Count++
			e.MS += s.MS
			if s.Status == "error" {
				e.Failed++
			}
		}
	}
	list := []Edge{}
	for _, e := range edges {
		e.MS /= float64(e.Count)
		list = append(list, *e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].To < list[j].To })
	return list
}

type Thresholds struct {
	Minimum            int
	Latency, ErrorRate float64
}
type Candidate struct {
	Service, Path, Level                          string
	Local, Slow, Timeout, Connection, Unavailable int
	Peak, Reference                               float64
	Trace                                         string
	Score                                         int
}
type Event struct {
	Time        int64
	Text, Trace string
}
type Finding struct {
	Category, Severity, Summary                          string
	Affected, Missing                                    []string
	Candidates                                           []Candidate
	Count, Failed, Slow, Timeout, Incomplete, Dependency int
	P95                                                  float64
	Events                                               []Event
}

func baseline(ts []Trace) map[string]float64 {
	values := map[string][]float64{}
	out := map[string]float64{}
	for _, t := range ts {
		if t.Code != 200 || len(t.Missing) > 0 {
			continue
		}
		for _, s := range t.Spans {
			if s.Kind == "server" {
				values[s.Service] = append(values[s.Service], s.MS)
			}
		}
	}
	for k, v := range values {
		out[k] = percentile(v, .95)
	}
	return out
}

// investigate accepts only observations. Fault settings and experiment names never enter this function.
func investigate(ts []Trace, down map[string]int, ref map[string]float64, limits Thresholds) Finding {
	f := Finding{Severity: "Warning"}
	affected := map[string]bool{}
	causes := map[string]*Candidate{}
	get := func(name string) *Candidate {
		if causes[name] == nil {
			causes[name] = &Candidate{Service: name, Reference: ref[name]}
		}
		return causes[name]
	}
	events := map[string]Event{}
	note := func(at int64, msg, id string) {
		if e, ok := events[msg]; !ok || at < e.Time {
			events[msg] = Event{at, msg, id}
		}
	}
	var ms []float64
	for _, t := range ts {
		f.Count++
		ms = append(ms, t.MS)
		bad := t.Code >= 400
		slow := t.MS >= limits.Latency
		gap := len(t.Missing) > 0
		if bad {
			f.Failed++
		}
		if slow {
			f.Slow++
		}
		if gap {
			f.Incomplete++
			note(t.End, "Incomplete trace • "+strings.Join(t.Missing, ", "), t.ID)
		}
		if !bad && !slow && !gap {
			continue
		}
		ids := map[string]Span{}
		symptom := map[string]bool{}
		dep, timeout := false, false
		for _, s := range t.Spans {
			ids[s.ID] = s
			if s.Kind == "client" && (s.Status == "error" || s.MS >= limits.Latency) {
				symptom[s.Parent] = true
				if s.Status == "error" {
					dep = true
				}
				if s.Error == "timeout" {
					timeout = true
				}
			}
		}
		if dep {
			f.Dependency++
		}
		if timeout {
			f.Timeout++
		}
		for _, s := range t.Spans {
			high := s.MS >= limits.Latency
			if s.Status == "ok" && !high {
				continue
			}
			affected[s.Service] = true
			if s.Kind == "client" {
				if s.Error == "connection" || s.Error == "timeout" {
					c := get(s.Peer)
					affected[s.Peer] = true
					if s.Error == "timeout" {
						c.Timeout++
					} else {
						c.Connection++
					}
					if c.Trace == "" {
						c.Trace = t.ID
						c.Path = path(ids, s) + " → " + s.Peer
					}
					note(s.End, s.Service+" → "+s.Peer+" • "+s.Error, t.ID)
				}
				continue
			}
			if high {
				note(s.End, s.Service+" exceeded latency threshold", t.ID)
			}
			if s.Status == "error" {
				note(s.End, fmt.Sprintf("%s returned %d • %s", s.Service, s.Code, s.Error), t.ID)
			}
			if symptom[s.ID] {
				continue
			}
			c := get(s.Service)
			if c.Path == "" {
				c.Path = path(ids, s)
				c.Trace = t.ID
			}
			if high {
				c.Slow++
				c.Peak = max(s.MS, c.Peak)
			}
			if s.Status == "error" && s.Error != "canceled" && s.Code >= 500 {
				c.Local++
			}
		}
	}
	f.P95 = percentile(ms, .95)
	var triggers []string
	n := limits.Minimum
	if f.Failed >= n && float64(f.Failed)/float64(f.Count) >= limits.ErrorRate {
		triggers = append(triggers, "Elevated errors")
		f.Severity = "Critical"
	}
	if f.Slow >= n {
		triggers = append(triggers, "High latency")
	}
	if f.Dependency >= n {
		triggers = append(triggers, "Dependency failures")
	}
	if f.Timeout >= n {
		triggers = append(triggers, "Repeated timeouts")
	}
	if f.Incomplete >= n {
		triggers = append(triggers, "Incomplete telemetry")
	}
	for _, name := range roles {
		if down[name] >= n {
			get(name).Unavailable = down[name]
			affected[name] = true
			triggers = append(triggers, name+" offline")
			f.Severity = "Critical"
		}
		if affected[name] {
			f.Affected = append(f.Affected, name)
		}
	}
	if len(triggers) == 0 {
		return Finding{}
	}
	f.Category = strings.Join(triggers, " · ")
	for _, c := range causes {
		if max(c.Local, c.Slow, c.Connection, c.Timeout, c.Unavailable) < n {
			continue
		}
		c.Score = 1
		c.Level = "Indirect"
		if c.Slow >= n || c.Local >= n || c.Unavailable >= n {
			c.Score = 2
			c.Level = "Direct"
		}
		if c.Reference > 0 && c.Peak > 2*c.Reference && c.Slow >= n || c.Unavailable >= n && c.Connection >= n {
			c.Score++
			c.Level = "Corroborated"
		}
		f.Candidates = append(f.Candidates, *c)
	}
	sort.Slice(f.Candidates, func(i, j int) bool {
		a, b := f.Candidates[i], f.Candidates[j]
		if a.Score == b.Score {
			return a.Service < b.Service
		}
		return a.Score > b.Score
	})
	switch len(f.Candidates) {
	case 0:
		f.Summary = "Insufficient evidence to isolate a service. Check collection gaps and client input."
	case 1:
		f.Summary = "Likely origin • " + f.Candidates[0].Service + ". Failing callers on the path may be propagating the symptom."
	default:
		f.Summary = "Multiple plausible contributors. Independent anomalies prevent a single attribution."
	}
	if f.Incomplete > 0 {
		f.Missing = append(f.Missing, fmt.Sprintf("%d incomplete traces. Missing responses may reflect network or collection failures.", f.Incomplete))
	}
	if len(ref) == 0 {
		f.Missing = append(f.Missing, "No healthy reference recorded. Absolute thresholds only.")
	}
	if f.Timeout > 0 {
		f.Missing = append(f.Missing, "A client deadline alone cannot distinguish a slow link from slow processing.")
	}
	for _, e := range events {
		f.Events = append(f.Events, e)
	}
	sort.Slice(f.Events, func(i, j int) bool {
		if f.Events[i].Time == f.Events[j].Time {
			return f.Events[i].Text < f.Events[j].Text
		}
		return f.Events[i].Time < f.Events[j].Time
	})
	return f
}
func path(ids map[string]Span, s Span) string {
	p := s.Service
	for i := 0; i < len(ids); i++ {
		parent, ok := ids[s.Parent]
		if !ok {
			break
		}
		if parent.Service != s.Service {
			p = parent.Service + " → " + p
		}
		s = parent
	}
	return p
}
