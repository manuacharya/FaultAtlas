package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	_ "github.com/mattn/go-sqlite3"
	"time"
)

type store struct{ *sql.DB }

func openStore(file string) (*store, error) {
	db, e := sql.Open("sqlite3", file+"?_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=3000")
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`
 CREATE TABLE IF NOT EXISTS spans(id TEXT PRIMARY KEY,trace TEXT NOT NULL,started INTEGER NOT NULL, service TEXT NOT NULL, payload TEXT NOT NULL, log TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS bytrace ON spans(trace,started);
 CREATE INDEX IF NOT EXISTS bytime ON spans(started DESC);
 CREATE TABLE IF NOT EXISTS history(kind TEXT,id INTEGER,data TEXT NOT NULL,PRIMARY KEY(kind,id));
 `)
	if e != nil {
		db.Close()
		return nil, e
	}
	return &store{db}, nil
}
func (d *store) collect(batch []Record) error {
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	st, e := tx.Prepare("INSERT INTO spans VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING")
	if e != nil {
		return e
	}
	defer st.Close()
	for _, r := range batch {
		p := r.Span
		if p.ID == "" || p.Trace == "" || r.Log.Trace != p.Trace || r.Log.Span != p.ID {
			return fmt.Errorf("invalid correlation")
		}
		if _, e = st.Exec(p.ID, p.Trace, p.Start, p.Service, string(encode(p)), string(encode(r.Log))); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (d *store) put(kind string, id int64, v any) error {
	_, e := d.Exec("INSERT OR REPLACE INTO history VALUES(?,?,?)", kind, id, string(encode(v)))
	return e
}
func history[T any](d *store, kind string, n int, id int64) []T {
	rows, e := d.Query("SELECT data FROM history WHERE kind=? AND (?=0 OR id=?) ORDER BY id DESC LIMIT ?", kind, id, id, n)
	if e != nil {
		return nil
	}
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		var b []byte
		var v T
		if rows.Scan(&b) == nil && json.Unmarshal(b, &v) == nil {
			items = append(items, v)
		}
	}
	return items
}
func (d *store) traces(since int64, limit int, id, service string, logs bool) []Trace {
	cols := "payload"
	if logs {
		cols += ",log"
	}
	query := "SELECT " + cols + " FROM spans WHERE trace IN (SELECT DISTINCT trace FROM spans WHERE started>=? AND (?='' OR trace LIKE ?||'%') AND (?='' OR service=?) ORDER BY started DESC LIMIT ?) ORDER BY started DESC"
	rows, e := d.Query(query, since, id, id, service, service, limit)
	if e != nil {
		return nil
	}
	defer rows.Close()
	ts := []Trace{}
	index := map[string]int{}
	for rows.Next() {
		var b, l []byte
		var s Span
		if logs {
			e = rows.Scan(&b, &l)
		} else {
			e = rows.Scan(&b)
		}
		if e != nil || json.Unmarshal(b, &s) != nil {
			continue
		}
		i, ok := index[s.Trace]
		if !ok {
			i = len(ts)
			index[s.Trace] = i
			ts = append(ts, Trace{ID: s.Trace})
		}
		t := &ts[i]
		t.Spans = append(t.Spans, s)
		if logs {
			var log Log
			if json.Unmarshal(l, &log) == nil {
				t.Logs = append(t.Logs, log)
			}
		}
	}
	for i := range ts {
		ts[i].link()
	}
	return ts
}
func (d *store) trim() {
	d.Exec("DELETE FROM spans WHERE started < (SELECT started FROM spans ORDER BY started DESC LIMIT 1 OFFSET 20999) OR started<?", time.Now().Add(-24*time.Hour).UnixMicro())
	for k, n := range map[string]int{"observation": 900, "incident": 100, "run": 100, "report": 200, "action": 200} {
		d.Exec("DELETE FROM history WHERE kind=? AND id IN (SELECT id FROM history WHERE kind=? ORDER BY id DESC LIMIT -1 OFFSET ?)", k, k, n)
	}
}
