// Package metrics persists the DNS query log and computes dashboard aggregations.
package metrics

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo)
)

// Store wraps the SQLite query log.
type Store struct {
	db               *sql.DB
	retention        time.Duration // raw query-log retention
	historyRetention time.Duration // daily-rollup retention (for long-range trends)
}

// secondsPerDay is the rollup bucket size; days are UTC-midnight unix timestamps.
const secondsPerDay = 86400

// QueryRecord is one logged DNS query.
type QueryRecord struct {
	Time    time.Time
	Client  string
	Name    string
	QType   string
	Blocked bool
	Reason  string
}

// Open opens (creating if needed) the SQLite database at path. retention bounds
// the raw query log; historyRetention bounds the daily rollups used for trends.
func Open(path string, retention, historyRetention time.Duration) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: serialize writers to avoid "database is locked"
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL;`); err != nil {
		return nil, err
	}
	s := &Store{db: db, retention: retention, historyRetention: historyRetention}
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

		-- Daily rollups: per-day totals and per-day per-domain counts, so long-range
		-- trends don't need the (short-lived) raw log. day = UTC-midnight unix ts.
		CREATE TABLE IF NOT EXISTS daily_stats (
			day     INTEGER PRIMARY KEY,   -- unix seconds at UTC midnight
			total   INTEGER NOT NULL,
			blocked INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS daily_domain_stats (
			day     INTEGER NOT NULL,
			name    TEXT    NOT NULL,
			queries INTEGER NOT NULL,
			blocked INTEGER NOT NULL,
			PRIMARY KEY (day, name)
		);

		-- First time each domain was ever seen, for the "new domains" view.
		CREATE TABLE IF NOT EXISTS domain_first_seen (
			name       TEXT PRIMARY KEY,
			first_seen INTEGER NOT NULL   -- unix seconds
		);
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
	if _, err := s.db.Exec(
		`INSERT INTO queries (ts, client, name, qtype, blocked, reason) VALUES (?, ?, ?, ?, ?, ?)`,
		r.Time.Unix(), r.Client, r.Name, r.QType, blocked, r.Reason,
	); err != nil {
		return err
	}
	// Record the first time we ever saw this domain (kept even after the raw
	// query is pruned) for the "new domains" view.
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO domain_first_seen (name, first_seen) VALUES (?, ?)`,
		r.Name, r.Time.Unix(),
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

// Summary returns totals over the given window (e.g. last 24h). Long windows are
// answered from daily rollups plus the recent raw log; short windows from raw.
func (s *Store) Summary(window time.Duration) (Stats, error) {
	since := time.Now().Add(-window).Unix()
	var total, blocked int64
	if rollupFrom, rawFrom, ok := s.splitPoint(window); ok {
		var rt, rb, qt, qb int64
		if err := s.db.QueryRow(
			`SELECT COALESCE(SUM(total),0), COALESCE(SUM(blocked),0) FROM daily_stats WHERE day >= ?`,
			rollupFrom).Scan(&rt, &rb); err != nil {
			return Stats{}, err
		}
		if err := s.db.QueryRow(
			`SELECT COUNT(*), COALESCE(SUM(blocked),0) FROM queries WHERE ts >= ?`,
			rawFrom).Scan(&qt, &qb); err != nil {
			return Stats{}, err
		}
		total, blocked = rt+qt, rb+qb
	} else {
		row := s.db.QueryRow(
			`SELECT COUNT(*), COALESCE(SUM(blocked),0) FROM queries WHERE ts >= ?`, since)
		if err := row.Scan(&total, &blocked); err != nil {
			return Stats{}, err
		}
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

// TopBlocked returns the most-frequently-blocked domains in the window. Long
// windows merge rollup counts with the recent raw log; short windows use raw.
func (s *Store) TopBlocked(window time.Duration, limit int) ([]TopEntry, error) {
	if rollupFrom, rawFrom, ok := s.splitPoint(window); ok {
		return s.topBlockedFromRollups(rollupFrom, rawFrom, limit)
	}
	return s.topBy("name", true, window, limit)
}

// TopClients returns the busiest clients in the window.
func (s *Store) TopClients(window time.Duration, limit int) ([]TopEntry, error) {
	return s.topBy("client", false, window, limit)
}

// TopAllowed returns the most-frequently-*allowed* (not blocked) domains in the
// window, from the raw query log. Used by the privacy score to find known
// trackers still reaching this machine. Raw-only: the score uses short windows,
// and the daily rollups don't separate allowed-vs-blocked per domain.
func (s *Store) TopAllowed(window time.Duration, limit int) ([]TopEntry, error) {
	since := time.Now().Add(-window).Unix()
	rows, err := s.db.Query(
		`SELECT name, COUNT(*) c FROM queries WHERE ts >= ? AND blocked = 0
		 GROUP BY name ORDER BY c DESC LIMIT ?`, since, limit)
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
	return scanQueries(rows)
}

// Search returns recent queries whose domain contains q (case-insensitive
// substring), newest first. An empty q behaves like Recent.
func (s *Store) Search(q string, limit int) ([]QueryRecord, error) {
	rows, err := s.db.Query(
		`SELECT ts, client, name, qtype, blocked, reason FROM queries
		 WHERE name LIKE ? ESCAPE '\' ORDER BY id DESC LIMIT ?`, "%"+likeEscape(q)+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanQueries(rows)
}

// DomainRecent returns the most recent raw queries for a single domain.
func (s *Store) DomainRecent(name string, limit int) ([]QueryRecord, error) {
	rows, err := s.db.Query(
		`SELECT ts, client, name, qtype, blocked, reason FROM queries
		 WHERE name = ? ORDER BY id DESC LIMIT ?`, name, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanQueries(rows)
}

// DomainStats returns per-day counts for a single domain over the window (rollups
// for past days plus the recent raw log) and the totals.
func (s *Store) DomainStats(name string, window time.Duration) (total, blocked int64, series []Bucket, err error) {
	rollupFrom, rawFrom, ok := s.splitPoint(window)
	if ok {
		rows, e := s.db.Query(
			`SELECT day, queries, blocked FROM daily_domain_stats WHERE name = ? AND day >= ? ORDER BY day`,
			name, rollupFrom)
		if e != nil {
			return 0, 0, nil, e
		}
		for rows.Next() {
			var b Bucket
			if e := rows.Scan(&b.Time, &b.Total, &b.Blocked); e != nil {
				rows.Close()
				return 0, 0, nil, e
			}
			series = append(series, b)
		}
		rows.Close()
		if e := rows.Err(); e != nil {
			return 0, 0, nil, e
		}
	} else {
		rawFrom = time.Now().Add(-window).Unix()
	}
	raw, e := s.db.Query(
		`SELECT (ts/?)*?, COUNT(*), COALESCE(SUM(blocked),0)
		 FROM queries WHERE name = ? AND ts >= ? GROUP BY 1 ORDER BY 1`,
		secondsPerDay, secondsPerDay, name, rawFrom)
	if e != nil {
		return 0, 0, nil, e
	}
	defer raw.Close()
	for raw.Next() {
		var b Bucket
		if e := raw.Scan(&b.Time, &b.Total, &b.Blocked); e != nil {
			return 0, 0, nil, e
		}
		series = append(series, b)
	}
	if e := raw.Err(); e != nil {
		return 0, 0, nil, e
	}
	for _, b := range series {
		total += b.Total
		blocked += b.Blocked
	}
	return total, blocked, series, nil
}

// NewDomain is a domain first seen recently, for the "new domains" view.
type NewDomain struct {
	Name      string `json:"name"`
	FirstSeen int64  `json:"first_seen"` // unix seconds
	Count     int64  `json:"count"`      // occurrences in the raw log
	Blocked   bool   `json:"blocked"`    // ever blocked?
}

// NewDomains returns domains first seen on/after `since`, newest first. Counts and
// the blocked flag come from the raw log — new domains are recent, so this is
// complete within raw retention.
func (s *Store) NewDomains(since int64, limit int) ([]NewDomain, error) {
	rows, err := s.db.Query(`
		SELECT fs.name, fs.first_seen,
		       (SELECT COUNT(*) FROM queries q WHERE q.name = fs.name),
		       (SELECT COALESCE(MAX(blocked),0) FROM queries q WHERE q.name = fs.name)
		FROM domain_first_seen fs
		WHERE fs.first_seen >= ?
		ORDER BY fs.first_seen DESC
		LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewDomain
	for rows.Next() {
		var (
			d   NewDomain
			blk int
		)
		if err := rows.Scan(&d.Name, &d.FirstSeen, &d.Count, &blk); err != nil {
			return nil, err
		}
		d.Blocked = blk == 1
		out = append(out, d)
	}
	return out, rows.Err()
}

// scanQueries reads a query-log result set (ts, client, name, qtype, blocked, reason).
func scanQueries(rows *sql.Rows) ([]QueryRecord, error) {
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

// likeEscape escapes LIKE wildcards in user input (used with ESCAPE '\').
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// TimeSeries returns per-bucket total/blocked counts over window, bucketed by step.
type Bucket struct {
	Time    int64 `json:"time"`
	Total   int64 `json:"total"`
	Blocked int64 `json:"blocked"`
}

// Series buckets queries over the window into fixed-size steps. Long windows use
// daily rollups for past days plus the recent raw log; short windows use raw.
func (s *Store) Series(window, step time.Duration) ([]Bucket, error) {
	if rollupFrom, rawFrom, ok := s.splitPoint(window); ok {
		return s.seriesFromRollups(rollupFrom, rawFrom)
	}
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

// HourBucket is one hour-of-day slot (0-23, local time) in the daily-rhythm profile.
type HourBucket struct {
	Hour    int   `json:"hour"`
	Total   int64 `json:"total"`
	Blocked int64 `json:"blocked"`
}

// HourlyProfile aggregates queries by local hour of day over the window. Raw-log
// only — the daily rollups have no sub-day resolution — so the effective window
// is capped at the raw retention regardless of how long a window is requested.
func (s *Store) HourlyProfile(window time.Duration) ([]HourBucket, error) {
	since := time.Now().Add(-window).Unix()
	rows, err := s.db.Query(
		`SELECT CAST(strftime('%H', ts, 'unixepoch', 'localtime') AS INTEGER) AS h,
		        COUNT(*), COALESCE(SUM(blocked),0)
		 FROM queries WHERE ts >= ? GROUP BY h ORDER BY h`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HourBucket
	for rows.Next() {
		var b HourBucket
		if err := rows.Scan(&b.Hour, &b.Total, &b.Blocked); err != nil {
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

// Rollup folds completed days (before today) from the raw query log into the
// daily rollup tables. Idempotent — only days newer than the last rolled day are
// added — so it's safe to run at startup and on a timer, before Prune removes raw
// rows. Run it before Prune so no day is lost.
func (s *Store) Rollup(ctx context.Context) error {
	todayStart := (time.Now().Unix() / secondsPerDay) * secondsPerDay
	var maxDay sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(day) FROM daily_stats`).Scan(&maxDay); err != nil {
		return err
	}
	var from int64
	if maxDay.Valid {
		from = maxDay.Int64 + secondsPerDay // start of the first not-yet-rolled day
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO daily_stats (day, total, blocked)
		SELECT (ts/?)*?, COUNT(*), COALESCE(SUM(blocked),0)
		FROM queries WHERE ts >= ? AND ts < ? GROUP BY (ts/?)*?`,
		secondsPerDay, secondsPerDay, from, todayStart, secondsPerDay, secondsPerDay); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO daily_domain_stats (day, name, queries, blocked)
		SELECT (ts/?)*?, name, COUNT(*), COALESCE(SUM(blocked),0)
		FROM queries WHERE ts >= ? AND ts < ? GROUP BY (ts/?)*?, name`,
		secondsPerDay, secondsPerDay, from, todayStart, secondsPerDay, secondsPerDay)
	return err
}

// PruneRollups deletes rollup rows older than the history-retention window.
func (s *Store) PruneRollups(ctx context.Context) error {
	cutoff := (time.Now().Add(-s.historyRetention).Unix() / secondsPerDay) * secondsPerDay
	if _, err := s.db.ExecContext(ctx, `DELETE FROM daily_stats WHERE day < ?`, cutoff); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM daily_domain_stats WHERE day < ?`, cutoff)
	return err
}

// splitPoint decides how to answer a query over the given window. Within raw
// retention it returns ok=false (use the full-resolution raw log). For longer
// windows it returns the day-floored window start (for rollup reads) and the ts
// from which the raw log is authoritative (rows after the last rolled day), so
// rollups and raw combine with no gap and no double-counting.
func (s *Store) splitPoint(window time.Duration) (rollupFrom, rawFrom int64, ok bool) {
	if window <= s.retention {
		return 0, 0, false
	}
	var maxDay sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(day) FROM daily_stats`).Scan(&maxDay); err != nil || !maxDay.Valid {
		return 0, 0, false // no rollups yet — fall back to raw-only
	}
	windowStart := time.Now().Add(-window).Unix()
	rollupFrom = (windowStart / secondsPerDay) * secondsPerDay
	rawFrom = maxDay.Int64 + secondsPerDay
	return rollupFrom, rawFrom, true
}

// seriesFromRollups returns daily buckets: past days from rollups, recent days
// (on/after rawFrom) aggregated from the raw log.
func (s *Store) seriesFromRollups(rollupFrom, rawFrom int64) ([]Bucket, error) {
	var out []Bucket
	rows, err := s.db.Query(`SELECT day, total, blocked FROM daily_stats WHERE day >= ? ORDER BY day`, rollupFrom)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Time, &b.Total, &b.Blocked); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	raw, err := s.db.Query(
		`SELECT (ts/?)*? AS b, COUNT(*), COALESCE(SUM(blocked),0)
		 FROM queries WHERE ts >= ? GROUP BY b ORDER BY b`,
		secondsPerDay, secondsPerDay, rawFrom)
	if err != nil {
		return nil, err
	}
	defer raw.Close()
	for raw.Next() {
		var b Bucket
		if err := raw.Scan(&b.Time, &b.Total, &b.Blocked); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, raw.Err()
}

// topBlockedFromRollups merges per-domain blocked counts from the rollups (past
// days) and the recent raw log, then returns the top N.
func (s *Store) topBlockedFromRollups(rollupFrom, rawFrom int64, limit int) ([]TopEntry, error) {
	counts := make(map[string]int64)
	add := func(query string, arg int64) error {
		rows, err := s.db.Query(query, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var c int64
			if err := rows.Scan(&name, &c); err != nil {
				return err
			}
			counts[name] += c
		}
		return rows.Err()
	}
	if err := add(`SELECT name, SUM(blocked) FROM daily_domain_stats WHERE day >= ? GROUP BY name`, rollupFrom); err != nil {
		return nil, err
	}
	if err := add(`SELECT name, COUNT(*) FROM queries WHERE ts >= ? AND blocked = 1 GROUP BY name`, rawFrom); err != nil {
		return nil, err
	}
	out := make([]TopEntry, 0, len(counts))
	for k, v := range counts {
		if v > 0 { // drop domains that were only ever allowed
			out = append(out, TopEntry{Key: k, Count: v})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
