// Package rules persists user-defined whitelist/blacklist overrides and keeps
// the blocklist engine's in-memory rule set in sync.
package rules

import (
	"database/sql"

	_ "modernc.org/sqlite"

	"github.com/prasta1/bottomlesshole/core/internal/blocklist"
)

// Store persists rules and applies them to an Engine.
type Store struct {
	db     *sql.DB
	engine *blocklist.Engine
}

// Open opens the rules table in the SQLite database at path and loads existing
// rules into the engine.
func Open(path string, engine *blocklist.Engine) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS rules (
			id      INTEGER PRIMARY KEY AUTOINCREMENT,
			kind    INTEGER NOT NULL,   -- 0 allow, 1 block
			pattern TEXT    NOT NULL UNIQUE
		);`); err != nil {
		return nil, err
	}
	s := &Store{db: db, engine: engine}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// List returns all persisted rules.
func (s *Store) List() ([]blocklist.Rule, error) {
	rows, err := s.db.Query(`SELECT id, kind, pattern FROM rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []blocklist.Rule
	for rows.Next() {
		var r blocklist.Rule
		var kind int
		if err := rows.Scan(&r.ID, &kind, &r.Pattern); err != nil {
			return nil, err
		}
		r.Kind = blocklist.RuleKind(kind)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Add inserts a rule and refreshes the engine.
func (s *Store) Add(kind blocklist.RuleKind, pattern string) (blocklist.Rule, error) {
	res, err := s.db.Exec(
		`INSERT INTO rules (kind, pattern) VALUES (?, ?)
		 ON CONFLICT(pattern) DO UPDATE SET kind = excluded.kind`,
		int(kind), pattern)
	if err != nil {
		return blocklist.Rule{}, err
	}
	id, _ := res.LastInsertId()
	if err := s.reload(); err != nil {
		return blocklist.Rule{}, err
	}
	return blocklist.Rule{ID: id, Kind: kind, Pattern: pattern}, nil
}

// Delete removes a rule by id and refreshes the engine.
func (s *Store) Delete(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM rules WHERE id = ?`, id); err != nil {
		return err
	}
	return s.reload()
}

// reload pushes the current persisted rules into the engine.
func (s *Store) reload() error {
	rules, err := s.List()
	if err != nil {
		return err
	}
	return s.engine.SetRules(rules)
}
