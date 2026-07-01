// Package metrics persists the DNS query log and computes dashboard aggregations.
package metrics

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo)
)

// Store wraps the SQLite query log.
type Store struct {
	db        *sql.DB
	retention time.Duration
}

// QueryRecord is one logged DNS query.
type QueryRecord struct {
	Time    time.Time
	Client  string
	Name    string
	QType   string
	Blocked bool
	Reason  string
}

// Open opens (creating if needed) the SQLite database at path.
func Open(path string, retention time.Duration) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: serialize writers to avoid "database is locked"
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;`); err != nil {
		return nil, err
	}
	s := &Store{db: db, retention: retention}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS queries (
			id      INTEGER PRIMARY KEY AUTOINCREMENT,
			ts      INTEGER NOT NULL,          -- unix seconds
			client  TEXT    NOT NULL,
			name    TEXT    NOT NULL,
			qtype   TEXT    NOT NULL,
			blocked INTEGER NOT NULL,          -- 0/1
			reason  TEXT    NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_queries_ts ON queries(ts);
		CREATE INDEX IF NOT EXISTS idx_queries_blocked ON queries(blocked);
		CREATE INDEX IF NOT EXISTS idx_queries_name ON queries(name);
	`)
	return err
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Log records a single query. Errors are returned but callers typically only log them.
func (s *Store) Log(r QueryRecord) error {
	blocked := 0
	if r.Blocked {
		blocked = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO queries (ts, client, name, qtype, blocked, reason) VALUES (?, ?, ?, ?, ?, ?)`,
		r.Time.Unix(), r.Client, r.Name, r.QType, blocked, r.Reason,
	)
	return err
}

// Stats is the top-level dashboard summary.
type Stats struct {
	Total       int64   `json:"total"`
	Blocked     int64   `json:"blocked"`
	BlockedPct  float64 `json:"blocked_pct"`
	Since       int64   `json:"since"` // unix seconds
	SeriesLabel string  `json:"series_label"`
}

// Summary returns totals over the given window (e.g. last 24h).
func (s *Store) Summary(window time.Duration) (Stats, error) {
	since := time.Now().Add(-window).Unix()
	var total, blocked int64
	row := s.db.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(blocked),0) FROM queries WHERE ts >= ?`, since)
	if err := row.Scan(&total, &blocked); err != nil {
		return Stats{}, err
	}
	st := Stats{Total: total, Blocked: blocked, Since: since, SeriesLabel: window.String()}
	if total > 0 {
		st.BlockedPct = float64(blocked) / float64(total) * 100
	}
	return st, nil
}

// TopEntry is a single row in a "top N" list.
type TopEntry struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}

// TopBlocked returns the most-frequently-blocked domains in the window.
func (s *Store) TopBlocked(window time.Duration, limit int) ([]TopEntry, error) {
	return s.topBy("name", true, window, limit)
}

// TopClients returns the busiest clients in the window.
func (s *Store) TopClients(window time.Duration, limit int) ([]TopEntry, error) {
	return s.topBy("client", false, window, limit)
}

func (s *Store) topBy(col string, blockedOnly bool, window time.Duration, limit int) ([]TopEntry, error) {
	since := time.Now().Add(-window).Unix()
	q := fmt.Sprintf(
		`SELECT %s, COUNT(*) c FROM queries WHERE ts >= ? %s GROUP BY %s ORDER BY c DESC LIMIT ?`,
		col, map[bool]string{true: "AND blocked = 1", false: ""}[blockedOnly], col)
	rows, err := s.db.Query(q, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopEntry
	for rows.Next() {
		var e TopEntry
		if err := rows.Scan(&e.Key, &e.Count); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Recent returns the most recent queries, newest first.
func (s *Store) Recent(limit int) ([]QueryRecord, error) {
	rows, err := s.db.Query(
		`SELECT ts, client, name, qtype, blocked, reason FROM queries ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueryRecord
	for rows.Next() {
		var (
			ts      int64
			blocked int
			r       QueryRecord
		)
		if err := rows.Scan(&ts, &r.Client, &r.Name, &r.QType, &blocked, &r.Reason); err != nil {
			return nil, err
		}
		r.Time = time.Unix(ts, 0)
		r.Blocked = blocked == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// TimeSeries returns per-bucket total/blocked counts over window, bucketed by step.
type Bucket struct {
	Time    int64 `json:"time"`
	Total   int64 `json:"total"`
	Blocked int64 `json:"blocked"`
}

// Series buckets queries over the window into fixed-size steps.
func (s *Store) Series(window, step time.Duration) ([]Bucket, error) {
	since := time.Now().Add(-window).Unix()
	stepSec := int64(step.Seconds())
	if stepSec <= 0 {
		stepSec = 3600
	}
	rows, err := s.db.Query(
		`SELECT (ts/?)*? AS bucket, COUNT(*), COALESCE(SUM(blocked),0)
		 FROM queries WHERE ts >= ? GROUP BY bucket ORDER BY bucket`,
		stepSec, stepSec, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Time, &b.Total, &b.Blocked); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Prune deletes query rows older than the retention window. Meant to run on a timer.
func (s *Store) Prune(ctx context.Context) error {
	cutoff := time.Now().Add(-s.retention).Unix()
	_, err := s.db.ExecContext(ctx, `DELETE FROM queries WHERE ts < ?`, cutoff)
	return err
}
