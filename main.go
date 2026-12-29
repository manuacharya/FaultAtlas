package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const version = "1.0.0"

//go:embed web/*
var web embed.FS

type child struct {
	cmd  *exec.Cmd
	done chan struct{}
}
type plane struct {
	sync.Mutex
	ctx             context.Context
	db              *store
	urls            map[string]string
	token           string
	children        map[string]*child
	limits          Thresholds
	down            map[string]int
	floor, nextTrim int64
	reference       map[string]float64
	stats           []Stats
	edges           []Edge
	trend           []Sample
	incident        *Incident
	run             *Run
	fault           Fault
	workers         sync.WaitGroup
}
type Sample struct {
	Time  int64
	Stats []Stats
}

func listen(port int) (net.Listener, error) {
	return net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
}
func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := http.Server{Handler: h, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 16384}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(c)
		close(done)
	}()
	e := srv.Serve(ln)
	if e == http.ErrServerClosed {
		<-done
		return nil
	}
	return e
}
func (p *plane) spawn(role string, ln net.Listener) error {
	defer ln.Close()
	file, e := ln.(*net.TCPListener).File()
	if e != nil {
		return e
	}
	defer file.Close()
	binary, e := os.Executable()
	if e != nil {
		return e
	}
	cmd := exec.Command(binary, "-role", role)
	cmd.ExtraFiles = []*os.File{file}
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "FAULTATLAS_KEY="+p.token, "FAULTATLAS_URLS="+string(encode(p.urls)), "GOMAXPROCS=2")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if e = cmd.Start(); e != nil {
		return e
	}
	c := &child{cmd, make(chan struct{})}
	p.children[role] = c
	go func() { cmd.Wait(); close(c.done) }()
	return nil
}
func (p *plane) stop(role string) {
	c := p.children[role]
	if c == nil {
		return
	}
	c.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.done:
	case <-time.After(4 * time.Second):
		c.cmd.Process.Kill()
		<-c.done
	}
	delete(p.children, role)
}
func (p *plane) probe(role string) Stats {
	s := Stats{Name: role}
	c := p.children[role]
	if c == nil {
		return s
	}
	select {
	case <-c.done:
		return s
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", p.urls[role]+"/health", nil)
	res, e := client.Do(req)
	if e == nil {
		defer res.Body.Close()
		if !readStats(res, &s) || s.Name != role {
			return Stats{Name: role}
		}
	}
	return s
}
func (p *plane) ready(role string) bool {
	for range 50 {
		if p.probe(role).Healthy {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}
func (p *plane) restore() error {
	for _, role := range roles {
		c := p.children[role]
		if c != nil {
			select {
			case <-c.done:
				delete(p.children, role)
			default:
				continue
			}
		}
		ln, e := net.Listen("tcp4", p.urls[role][7:])
		if e != nil {
			return e
		}
		if e = p.spawn(role, ln); e != nil {
			return e
		}
		if !p.ready(role) {
			return fmt.Errorf("%s failed health check", role)
		}
	}
	return nil
}
func run(ctx context.Context, ports map[string]int, file string, limits Thresholds) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	db, e := openStore(file)
	if e != nil {
		return e
	}
	defer db.Close()
	key := make([]byte, 32)
	rand.Read(key)
	p := &plane{ctx: ctx, db: db, limits: limits, token: hex.EncodeToString(key), urls: map[string]string{}, children: map[string]*child{}, down: map[string]int{}, floor: now()}
	if h := history[Incident](db, "incident", 1, 0); len(h) > 0 && h[0].Status != "Resolved" {
		p.incident = &h[0]
		if p.incident.Status == "Monitoring recovery" {
			p.incident.transition("Insufficient evidence")
			p.incident.event("Recovery interrupted by restart. Verify again.")
			p.save("incident", p.incident.ID, p.incident)
		}
	}
	if h := history[map[string]float64](db, "reference", 1, 0); len(h) > 0 {
		p.reference = h[0]
	}
	listeners := map[string]net.Listener{}
	defer func() {
		cancel()
		p.workers.Wait()
		for _, r := range roles {
			p.stop(r)
		}
		for _, l := range listeners {
			l.Close()
		}
	}()
	for _, r := range append([]string{"control"}, roles...) {
		ln, e := listen(ports[r])
		if e != nil {
			return e
		}
		listeners[r] = ln
		p.urls[r] = "http://" + ln.Addr().String()
	}
	for _, r := range roles {
		if e = p.spawn(r, listeners[r]); e != nil {
			return e
		}
	}
	for _, r := range roles {
		if !p.ready(r) {
			return fmt.Errorf("%s startup failed", r)
		}
	}
	p.observe()
	p.workers.Add(1)
	go func() {
		defer p.workers.Done()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.observe()
			}
		}
	}()
	assets, _ := fs.Sub(web, "web")
	log.Printf("FaultAtlas %s • %s", version, p.urls["control"])
	return serve(ctx, listeners["control"], p.routes(http.FileServer(http.FS(assets))))
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	role := flag.String("role", "control", "internal process role")
	file := flag.String("db", "data/faultatlas.db", "SQLite path")
	ports := map[string]*int{}
	for i, r := range append([]string{"control"}, roles...) {
		ports[r] = flag.Int(r+"-port", 8410+i, "loopback port (0 for automatic)")
	}
	var limits Thresholds
	flag.IntVar(&limits.Minimum, "minimum", 3, "minimum observations (2–10)")
	flag.Float64Var(&limits.Latency, "latency", 120, "slow request threshold in ms")
	flag.Float64Var(&limits.ErrorRate, "error-rate", .2, "error ratio threshold")
	flag.Parse()
	if slices.Contains(roles, *role) {
		if e := runService(ctx, *role); e != nil {
			log.Fatal(e)
		}
		return
	}
	if *role != "control" || limits.Minimum < 2 || limits.Minimum > 10 || !(limits.Latency >= 20 && limits.Latency <= 1000 && limits.ErrorRate > 0 && limits.ErrorRate <= 1) {
		log.Fatal("invalid configuration")
	}
	if *file == "data/faultatlas.db" {
		if e := os.MkdirAll("data", 0700); e != nil {
			log.Fatal(e)
		}
	}
	m := map[string]int{}
	for k, v := range ports {
		m[k] = *v
	}
	if e := run(ctx, m, *file, limits); e != nil {
		log.Fatal(e)
	}
}
