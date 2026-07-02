# Privacy Intelligence Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn BottomlessHole from a DNS sinkhole into "the sinkhole with a brain" — attribute blocked domains to the companies behind them, surface a "Who's Watching You" view, and show a transparent privacy score, all from the DNS query log we already collect.

**Architecture:** A new `core/internal/tracker` package (mirroring `internal/geo`) maps a domain → owning company/categories via a DuckDuckGo Tracker Radar dataset embedded with `go:embed`. Enrichment happens only at API read time — the DNS fast path is never touched. Two API changes (decorate existing lists + one new `/api/trackers` endpoint) feed new dashboard panels. No SQLite schema migration.

**Tech Stack:** Go 1.24 (`net/http`, `modernc.org/sqlite`, `golang.org/x/net/publicsuffix`, `//go:embed`), React + TypeScript (Tauri frontend), DuckDuckGo Tracker Radar (Apache-2.0 dataset).

**Spec:** `docs/superpowers/specs/2026-07-02-privacy-intelligence-design.md`

---

## Before you start

- **Branch:** this is a significant feature, so work on a branch:
  ```bash
  git checkout -b feature/privacy-intelligence
  ```
- **Commit trailer:** end every commit message in this plan with:
  ```
  Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
  ```
- **Where commands run:** Go commands run from `core/` (the module root). Frontend commands run from `app/`.
- **Decision baked in (resolves a spec open item):** no config key for the dataset — it is always embedded. Keeps the plan simple and the single-binary deploy intact.

## File structure

**Created:**
- `core/internal/tracker/tracker.go` — `Attribution`, `Classifier`, `NewFromJSON`, `Lookup` (the "brain").
- `core/internal/tracker/tracker_test.go` — lookup tests against a small fixture.
- `core/internal/tracker/tracker_db.json` — compiled dataset, embedded into the binary.
- `core/internal/tracker/embed.go` — `//go:embed` + `Default()` constructor.
- `core/internal/tracker/embed_test.go` — the embedded dataset parses and resolves a seed.
- `core/internal/tracker/score.go` — `Factor`, `PrivacyScore` (pure scoring).
- `core/internal/tracker/score_test.go` — scoring tests.
- `core/internal/api/trackers.go` — `buildTrackers` (pure company rollup + score glue) and its response types.
- `core/internal/api/trackers_test.go` — `buildTrackers` tests.
- `core/cmd/trackerdb/main.go` — offline compiler: Tracker Radar checkout → `tracker_db.json`.
- `scripts/build-tracker-db.sh` — clones Tracker Radar and runs the compiler.
- `app/src/WhoIsWatching.tsx` — `PrivacyScoreCard` + `WhoIsWatchingPanel` components.

**Modified:**
- `core/internal/metrics/store.go` — add `TopAllowed`.
- `core/internal/metrics/store_test.go` — test `TopAllowed`.
- `core/internal/api/api.go` — wire classifier into `Server`/`New`, add `/api/trackers` route + handler, enrich `/api/toplists` and `/api/queries`.
- `core/main.go` — construct `tracker.Default()` and pass it to `api.New`.
- `app/src/api.ts` — new types + `trackers()` client; owner/category fields on `TopEntry`/`QueryRecord`.
- `app/src/App.tsx` — fetch trackers, render score card + panel, add owner badge to `TopList`.
- `app/src/styles.css` — chip/score/company styles.
- `README.md` — short "Privacy intelligence" section.

---

## Task 1: `metrics.TopAllowed` — allowed-domain counts for the score

The privacy score needs the domains that were *allowed* (not blocked) in the window, so it can spot known trackers still reaching the machine. `TopBlocked` only returns blocked ones.

**Files:**
- Modify: `core/internal/metrics/store.go`
- Test: `core/internal/metrics/store_test.go`

- [ ] **Step 1: Write the failing test**

Add to `core/internal/metrics/store_test.go`:

```go
func TestTopAllowed(t *testing.T) {
	s, err := Open(t.TempDir()+"/test.db", time.Hour, 90*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now()
	log := func(name string, blocked bool, n int) {
		for i := 0; i < n; i++ {
			if err := s.Log(QueryRecord{Time: now, Client: "127.0.0.1", Name: name, QType: "A", Blocked: blocked, Reason: "x"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	log("tracker.example.", false, 3) // allowed  -> counts
	log("tracker.example.", true, 1)  // blocked  -> ignored
	log("ads.example.", true, 5)      // all blocked -> absent
	log("cdn.example.", false, 2)     // allowed  -> counts

	top, err := s.TopAllowed(time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, e := range top {
		got[e.Key] = e.Count
	}
	if len(top) != 2 || got["tracker.example."] != 3 || got["cdn.example."] != 2 {
		t.Errorf("TopAllowed = %+v, want tracker=3, cdn=2, no ads", top)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/metrics/ -run TestTopAllowed -v`
Expected: FAIL — `s.TopAllowed undefined (type *Store has no field or method TopAllowed)`

- [ ] **Step 3: Write minimal implementation**

Add to `core/internal/metrics/store.go` (after `TopClients`, near the other top-list methods):

```go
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
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/metrics/ -run TestTopAllowed -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add core/internal/metrics/store.go core/internal/metrics/store_test.go
git commit -m "Add metrics.TopAllowed for privacy-score inputs"
```

---

## Task 2: `tracker` package core — domain → company lookup

The "brain": reduce a domain to its registrable domain (eTLD+1) and look it up in an in-memory map.

**Files:**
- Create: `core/internal/tracker/tracker.go`
- Test: `core/internal/tracker/tracker_test.go`

> *Learning note:* `golang.org/x/net/publicsuffix` knows the Public Suffix List, so `EffectiveTLDPlusOne("securepubads.g.doubleclick.net")` returns `"doubleclick.net"` — the registrable domain. That's how a subdomain resolves to the same owner. It's already an indirect dependency; using it directly just promotes it (Step 5 runs `go mod tidy`).

- [ ] **Step 1: Write the failing test**

Create `core/internal/tracker/tracker_test.go`:

```go
package tracker

import "testing"

const fixture = `{
  "doubleclick.net": {"owner":"Google","parent":"Google","categories":["Advertising"],"prevalence":0.82,"fingerprinting":false},
  "facebook.net":    {"owner":"Meta","parent":"Meta","categories":["Social Network"],"prevalence":0.4,"fingerprinting":true}
}`

func TestLookup(t *testing.T) {
	c, err := NewFromJSON([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	// Exact registrable domain.
	if a := c.Lookup("doubleclick.net"); !a.Known || a.Owner != "Google" {
		t.Errorf("doubleclick.net = %+v, want Google/known", a)
	}
	// Subdomain walks up to the registrable domain.
	if a := c.Lookup("securepubads.g.doubleclick.net"); !a.Known || a.Owner != "Google" {
		t.Errorf("subdomain = %+v, want Google/known", a)
	}
	// Trailing dot (query names are stored FQDN) + fingerprinting flag.
	if a := c.Lookup("connect.facebook.net."); !a.Known || a.Owner != "Meta" || !a.Fingerprinting {
		t.Errorf("facebook.net. = %+v, want Meta/known/fingerprinting", a)
	}
	// Unknown domain reports Known=false.
	if a := c.Lookup("example.com"); a.Known {
		t.Errorf("example.com = %+v, want unknown", a)
	}
	// Garbage is safe.
	if a := c.Lookup(""); a.Known {
		t.Errorf("empty = %+v, want unknown", a)
	}
}

func TestNilClassifier(t *testing.T) {
	var c *Classifier
	if a := c.Lookup("doubleclick.net"); a.Known {
		t.Errorf("nil classifier should report unknown, got %+v", a)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/tracker/ -v`
Expected: FAIL — build error, `undefined: NewFromJSON` / package has no test target yet.

- [ ] **Step 3: Write minimal implementation**

Create `core/internal/tracker/tracker.go`:

```go
// Package tracker attributes domains to the companies that operate them, for the
// dashboard's privacy-intelligence view. It maps a domain to its owning entity,
// categories, and prevalence using a compiled DuckDuckGo Tracker Radar dataset.
//
// Lookups are pure and synchronous: a domain is reduced to its registrable
// domain (eTLD+1) and matched against an in-memory map. Unknown domains report
// Known=false. A nil or empty Classifier reports every domain as unknown, so the
// feature degrades to "no attribution" rather than failing.
package tracker

import (
	"encoding/json"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Attribution is what we know about the entity behind a domain.
type Attribution struct {
	Owner          string   `json:"owner,omitempty"`
	Parent         string   `json:"parent,omitempty"`
	Categories     []string `json:"categories,omitempty"`
	Prevalence     float64  `json:"prevalence,omitempty"`
	Fingerprinting bool     `json:"fingerprinting,omitempty"`
	Known          bool     `json:"known"`
}

// entry is one record in the compiled dataset, keyed by registrable domain.
type entry struct {
	Owner          string   `json:"owner"`
	Parent         string   `json:"parent"`
	Categories     []string `json:"categories"`
	Prevalence     float64  `json:"prevalence"`
	Fingerprinting bool     `json:"fingerprinting"`
}

// Classifier resolves domains to attributions from an in-memory map. The zero
// value (and a nil pointer) is a valid "disabled" classifier that reports every
// domain as unknown.
type Classifier struct {
	byDomain map[string]entry
}

// NewFromJSON builds a Classifier from a compiled dataset: a JSON object mapping
// registrable domain -> entry. A parse error is returned; callers wanting
// graceful degradation should fall back to an empty &Classifier{}.
func NewFromJSON(data []byte) (*Classifier, error) {
	var m map[string]entry
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &Classifier{byDomain: m}, nil
}

// Lookup attributes a domain to its operating entity. It reduces the domain to
// its registrable domain (eTLD+1) before matching, so subdomains resolve to the
// same owner. Unknown or unparseable domains report Known=false.
func (c *Classifier) Lookup(domain string) Attribution {
	if c == nil || len(c.byDomain) == 0 {
		return Attribution{}
	}
	name := strings.ToLower(strings.TrimSuffix(domain, "."))
	reg, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return Attribution{}
	}
	e, ok := c.byDomain[reg]
	if !ok {
		return Attribution{}
	}
	return Attribution{
		Owner:          e.Owner,
		Parent:         e.Parent,
		Categories:     e.Categories,
		Prevalence:     e.Prevalence,
		Fingerprinting: e.Fingerprinting,
		Known:          true,
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/tracker/ -v`
Expected: PASS (`TestLookup`, `TestNilClassifier`)

- [ ] **Step 5: Tidy modules and confirm the build**

Run: `cd core && go mod tidy && go build ./...`
Expected: no output, exit 0. `golang.org/x/net` moves to the direct `require` block in `go.mod`.

- [ ] **Step 6: Commit**

```bash
git add core/internal/tracker/tracker.go core/internal/tracker/tracker_test.go core/go.mod core/go.sum
git commit -m "Add tracker package: domain->company attribution via eTLD+1"
```

---

## Task 3: Embedded dataset + `Default()`

Bake a starter dataset into the binary so attribution works immediately (Task 10 adds the full-refresh script).

**Files:**
- Create: `core/internal/tracker/tracker_db.json`
- Create: `core/internal/tracker/embed.go`
- Test: `core/internal/tracker/embed_test.go`

- [ ] **Step 1: Create the starter dataset**

Create `core/internal/tracker/tracker_db.json` (real, well-known entries so it's useful before the full build):

```json
{
  "doubleclick.net": {"owner":"Google","parent":"Google","categories":["Advertising"],"prevalence":0.82,"fingerprinting":false},
  "google-analytics.com": {"owner":"Google","parent":"Google","categories":["Analytics"],"prevalence":0.7,"fingerprinting":false},
  "googletagmanager.com": {"owner":"Google","parent":"Google","categories":["Tag Manager"],"prevalence":0.6,"fingerprinting":false},
  "googlesyndication.com": {"owner":"Google","parent":"Google","categories":["Advertising"],"prevalence":0.5,"fingerprinting":false},
  "facebook.net": {"owner":"Meta","parent":"Meta","categories":["Social Network"],"prevalence":0.4,"fingerprinting":true},
  "facebook.com": {"owner":"Meta","parent":"Meta","categories":["Social Network"],"prevalence":0.45,"fingerprinting":true},
  "amazon-adsystem.com": {"owner":"Amazon","parent":"Amazon","categories":["Advertising"],"prevalence":0.3,"fingerprinting":false},
  "scorecardresearch.com": {"owner":"Comscore","parent":"Comscore","categories":["Analytics"],"prevalence":0.2,"fingerprinting":false},
  "adnxs.com": {"owner":"Microsoft","parent":"Microsoft","categories":["Advertising"],"prevalence":0.25,"fingerprinting":false},
  "criteo.com": {"owner":"Criteo","parent":"Criteo","categories":["Advertising"],"prevalence":0.2,"fingerprinting":true},
  "hotjar.com": {"owner":"Hotjar","parent":"Hotjar","categories":["Session Replay"],"prevalence":0.1,"fingerprinting":true},
  "doubleverify.com": {"owner":"DoubleVerify","parent":"DoubleVerify","categories":["Ad Fraud"],"prevalence":0.1,"fingerprinting":true}
}
```

- [ ] **Step 2: Write the failing test**

Create `core/internal/tracker/embed_test.go`:

```go
package tracker

import "testing"

// TestDefaultLoadsEmbedded checks the compiled-in dataset parses and resolves a
// known seed entry. If this fails, tracker_db.json is malformed.
func TestDefaultLoadsEmbedded(t *testing.T) {
	c := Default()
	if a := c.Lookup("doubleclick.net"); !a.Known || a.Owner == "" {
		t.Errorf("embedded lookup of doubleclick.net = %+v, want a known owner", a)
	}
}
```

- [ ] **Step 3: Run test to verify it fails**

Run: `cd core && go test ./internal/tracker/ -run TestDefaultLoadsEmbedded -v`
Expected: FAIL — `undefined: Default`

- [ ] **Step 4: Write the embed + `Default`**

Create `core/internal/tracker/embed.go`:

```go
package tracker

import (
	_ "embed"
	"log/slog"
)

//go:embed tracker_db.json
var embeddedDB []byte

// Default builds the Classifier from the dataset compiled into the binary. If the
// embedded data can't be parsed, it logs and returns an empty (disabled)
// classifier so the daemon still runs and simply shows no attribution.
func Default() *Classifier {
	c, err := NewFromJSON(embeddedDB)
	if err != nil {
		slog.Warn("tracker dataset failed to parse; attribution disabled", "err", err)
		return &Classifier{}
	}
	return c
}
```

- [ ] **Step 5: Run test to verify it passes**

Run: `cd core && go test ./internal/tracker/ -v`
Expected: PASS (all three tests)

- [ ] **Step 6: Commit**

```bash
git add core/internal/tracker/tracker_db.json core/internal/tracker/embed.go core/internal/tracker/embed_test.go
git commit -m "Embed starter tracker dataset with go:embed"
```

---

## Task 4: `PrivacyScore` — transparent, explainable scoring

Pure function: given the distinct known-tracker companies still reaching the machine (allowed queries), return a 0–100 score (higher = better protected) plus the factor breakdown.

**Files:**
- Create: `core/internal/tracker/score.go`
- Test: `core/internal/tracker/score_test.go`

- [ ] **Step 1: Write the failing test**

Create `core/internal/tracker/score_test.go`:

```go
package tracker

import "testing"

func TestPrivacyScore(t *testing.T) {
	// No leaks -> perfect score, no factors.
	if s, f := PrivacyScore(nil); s != 100 || len(f) != 0 {
		t.Errorf("empty = %d/%v, want 100/[]", s, f)
	}

	leaked := []Attribution{
		{Owner: "Google", Prevalence: 0.82, Known: true},                     // 4 + round(4.92)=5      -> 9
		{Owner: "EvilFP", Prevalence: 0.5, Fingerprinting: true, Known: true}, // 4 + round(3)=3 + 4     -> 11
	}
	s, f := PrivacyScore(leaked)
	if s != 80 { // 100 - 9 - 11
		t.Errorf("score = %d, want 80", s)
	}
	// Worst (most negative) first: EvilFP (-11) before Google (-9).
	if len(f) != 2 || f[0].Delta != -11 || f[1].Delta != -9 {
		t.Errorf("factors = %+v, want [-11,-9]", f)
	}
}

func TestPrivacyScoreFloor(t *testing.T) {
	var many []Attribution
	for i := 0; i < 50; i++ {
		many = append(many, Attribution{Owner: "X", Prevalence: 1, Fingerprinting: true, Known: true})
	}
	if s, _ := PrivacyScore(many); s != 0 {
		t.Errorf("score = %d, want 0 (clamped)", s)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/tracker/ -run TestPrivacyScore -v`
Expected: FAIL — `undefined: PrivacyScore`

- [ ] **Step 3: Write the implementation**

Create `core/internal/tracker/score.go`:

```go
package tracker

import (
	"fmt"
	"sort"
)

// Factor is one contribution to the privacy score, shown to the user so the
// number is explainable rather than a black box. Delta is negative (a penalty).
type Factor struct {
	Label string `json:"label"`
	Delta int    `json:"delta"`
}

// Scoring weights, tunable and kept in one place. A leaked company costs a base
// penalty plus up to penPrev scaled by how much of the web it sees, plus penFP
// if it fingerprints.
const (
	scoreBase = 100
	penBase   = 4
	penPrev   = 6
	penFP     = 4
)

// PrivacyScore computes a 0..100 score (higher = better protected) from the
// distinct known-tracker companies that had allowed (unblocked) queries in the
// window — i.e. trackers still reaching this machine. Callers must pass at most
// one Attribution per company (deduped by owner). Returns the score and the
// per-company factor breakdown, worst first.
func PrivacyScore(leaked []Attribution) (int, []Factor) {
	factors := make([]Factor, 0, len(leaked))
	total := 0
	for _, a := range leaked {
		pen := penBase + int(a.Prevalence*float64(penPrev)+0.5)
		note := "reachable (allowed)"
		if a.Fingerprinting {
			pen += penFP
			note = "reachable (allowed, fingerprinter)"
		}
		total += pen
		factors = append(factors, Factor{
			Label: fmt.Sprintf("%s %s", a.Owner, note),
			Delta: -pen,
		})
	}
	score := scoreBase - total
	if score < 0 {
		score = 0
	}
	sort.Slice(factors, func(i, j int) bool { return factors[i].Delta < factors[j].Delta })
	return score, factors
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/tracker/ -v`
Expected: PASS (all tracker tests)

- [ ] **Step 5: Commit**

```bash
git add core/internal/tracker/score.go core/internal/tracker/score_test.go
git commit -m "Add transparent privacy score with explainable factors"
```

---

## Task 5: `buildTrackers` — company rollup + score (pure glue)

Roll blocked domains up by company and compute the score from allowed known-trackers. Pure (no I/O) so it's unit-testable without an HTTP server. Lives in its own file to keep `api.go` focused.

**Files:**
- Create: `core/internal/api/trackers.go`
- Test: `core/internal/api/trackers_test.go`

- [ ] **Step 1: Write the failing test**

Create `core/internal/api/trackers_test.go`:

```go
package api

import (
	"testing"

	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
)

const trackerFixture = `{
  "doubleclick.net":       {"owner":"Google","parent":"Google","categories":["Advertising"],"prevalence":0.8,"fingerprinting":false},
  "google-analytics.com":  {"owner":"Google","parent":"Google","categories":["Analytics"],"prevalence":0.7,"fingerprinting":false},
  "facebook.net":          {"owner":"Meta","parent":"Meta","categories":["Social Network"],"prevalence":0.4,"fingerprinting":true}
}`

func TestBuildTrackers(t *testing.T) {
	c, err := tracker.NewFromJSON([]byte(trackerFixture))
	if err != nil {
		t.Fatal(err)
	}

	blocked := []metrics.TopEntry{
		{Key: "ads.doubleclick.net.", Count: 100},
		{Key: "google-analytics.com.", Count: 50},
		{Key: "connect.facebook.net.", Count: 10},
		{Key: "unknown-domain.example.", Count: 999}, // not in dataset -> ignored
	}
	allowed := []metrics.TopEntry{
		{Key: "www.facebook.net.", Count: 3}, // Meta leaking through
	}

	resp := buildTrackers(blocked, allowed, c, 3)

	if len(resp.Companies) != 2 {
		t.Fatalf("companies = %d, want 2 (unknown ignored)", len(resp.Companies))
	}
	g := resp.Companies[0] // Google ranks first: 150 blocked across 2 domains
	if g.Owner != "Google" || g.Blocked != 150 || g.DistinctDomains != 2 {
		t.Errorf("first company = %+v, want Google/150/2", g)
	}
	if resp.Score >= 100 {
		t.Errorf("score = %d, want < 100 (Meta leaked)", resp.Score)
	}
	if len(resp.Factors) != 1 {
		t.Errorf("factors = %+v, want 1 (Meta)", resp.Factors)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/api/ -run TestBuildTrackers -v`
Expected: FAIL — `undefined: buildTrackers`

- [ ] **Step 3: Write the implementation**

Create `core/internal/api/trackers.go`:

```go
package api

import (
	"sort"

	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
)

// trackerCompany is one company profiling this machine, aggregated across its
// blocked domains.
type trackerCompany struct {
	Owner           string   `json:"owner"`
	Parent          string   `json:"parent,omitempty"`
	Categories      []string `json:"categories,omitempty"`
	Blocked         int64    `json:"blocked"`
	DistinctDomains int      `json:"distinct_domains"`
	Examples        []string `json:"examples"`
	Prevalence      float64  `json:"prevalence"`
	Fingerprinting  bool     `json:"fingerprinting"`
}

// trackersResponse is the /api/trackers payload: an explainable privacy score
// plus the ranked companies profiling this machine.
type trackersResponse struct {
	Score     int              `json:"score"`
	Factors   []tracker.Factor `json:"factors"`
	Companies []trackerCompany `json:"companies"`
}

// buildTrackers rolls the window's blocked domains up by owning company, computes
// the privacy score from known trackers still reaching the machine via allowed
// queries, and returns the payload. Pure (no I/O) so it is unit-testable: the
// handler supplies the store results and the classifier. maxExamples caps the
// example domains kept per company.
func buildTrackers(blocked, allowed []metrics.TopEntry, c *tracker.Classifier, maxExamples int) trackersResponse {
	type agg struct {
		company trackerCompany
		seen    map[string]bool
	}
	byOwner := map[string]*agg{}
	order := []string{} // preserve first-seen order before sorting

	for _, e := range blocked {
		a := c.Lookup(e.Key)
		if !a.Known {
			continue
		}
		g, ok := byOwner[a.Owner]
		if !ok {
			g = &agg{
				company: trackerCompany{
					Owner: a.Owner, Parent: a.Parent, Categories: a.Categories,
					Prevalence: a.Prevalence, Fingerprinting: a.Fingerprinting,
				},
				seen: map[string]bool{},
			}
			byOwner[a.Owner] = g
			order = append(order, a.Owner)
		}
		g.company.Blocked += e.Count
		if !g.seen[e.Key] {
			g.seen[e.Key] = true
			g.company.DistinctDomains++
			if len(g.company.Examples) < maxExamples {
				g.company.Examples = append(g.company.Examples, e.Key)
			}
		}
	}

	companies := make([]trackerCompany, 0, len(order))
	for _, o := range order {
		companies = append(companies, byOwner[o].company)
	}
	sort.Slice(companies, func(i, j int) bool { return companies[i].Blocked > companies[j].Blocked })

	// Privacy score: distinct known-tracker companies with allowed queries.
	leakedByOwner := map[string]tracker.Attribution{}
	for _, e := range allowed {
		if a := c.Lookup(e.Key); a.Known {
			leakedByOwner[a.Owner] = a
		}
	}
	leaked := make([]tracker.Attribution, 0, len(leakedByOwner))
	for _, a := range leakedByOwner {
		leaked = append(leaked, a)
	}
	score, factors := tracker.PrivacyScore(leaked)

	return trackersResponse{Score: score, Factors: factors, Companies: companies}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/api/ -run TestBuildTrackers -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add core/internal/api/trackers.go core/internal/api/trackers_test.go
git commit -m "Add buildTrackers: company rollup + privacy score glue"
```

---

## Task 6: Wire the classifier into the API + `/api/trackers` endpoint

**Files:**
- Modify: `core/internal/api/api.go`
- Modify: `core/main.go`

- [ ] **Step 1: Add the classifier to `Server` and `New`**

In `core/internal/api/api.go`, add the import (in the existing import block, keeping order):

```go
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
```

Add the field to the `Server` struct (after `geo *geo.Locator`):

```go
	tracker *tracker.Classifier
```

Change the `New` signature to accept the classifier (add `classifier *tracker.Classifier` after `locator *geo.Locator`):

```go
func New(addr string, store *metrics.Store, updater Updater, engine *blocklist.Engine, dns DNSController, ruleStore *rules.Store, locator *geo.Locator, classifier *tracker.Classifier, version string) *Server {
	s := &Server{
		store: store, updater: updater, engine: engine,
		dns: dns, rules: ruleStore, geo: locator, tracker: classifier, version: version,
	}
```

Register the route (with the other `GET` routes, after `/api/toplists`):

```go
	mux.HandleFunc("GET /api/trackers", s.handleTrackers)
```

- [ ] **Step 2: Add the handler**

In `core/internal/api/api.go`, add near `handleToplists`:

```go
// handleTrackers returns the privacy-intelligence view for the window: which
// companies are profiling this machine (from blocked domains) and an explainable
// privacy score (from known trackers still reaching it via allowed queries). The
// rollup covers the top ~500 blocked/allowed domains — enough to capture the
// high-volume companies that matter.
func (s *Server) handleTrackers(w http.ResponseWriter, r *http.Request) {
	window := windowParam(r, 24*time.Hour)
	blocked, err := s.store.TopBlocked(window, 500)
	if err != nil {
		writeErr(w, err)
		return
	}
	allowed, err := s.store.TopAllowed(window, 500)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, buildTrackers(blocked, allowed, s.tracker, 5))
}
```

- [ ] **Step 3: Construct and pass the classifier in `main.go`**

In `core/main.go`, add the import (with the other internal imports):

```go
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
```

After the geo locator line (`locator := geo.New(...)`), add:

```go
	// Tracker attribution for the privacy-intelligence view (embedded dataset).
	classifier := tracker.Default()
```

Update the `api.New` call to pass `classifier` (after `locator`):

```go
	apiSrv := api.New(cfg.API.Listen, store, updater, engine, dnsSrv, ruleStore, locator, classifier, version)
```

- [ ] **Step 4: Verify it builds and all tests pass**

Run: `cd core && go build ./... && go test ./...`
Expected: build succeeds; all packages `ok` (including `internal/tracker`, `internal/api`, `internal/metrics`).

- [ ] **Step 5: Verify the endpoint returns valid JSON (offline smoke test)**

Run: `cd core && go vet ./...`
Expected: no output, exit 0. (A live curl check happens in Task 10 against the running daemon.)

- [ ] **Step 6: Commit**

```bash
git add core/internal/api/api.go core/main.go
git commit -m "Wire tracker classifier into API + add /api/trackers endpoint"
```

---

## Task 7: Enrich `/api/toplists` and `/api/queries` with attribution

Decorate the domain lists the dashboard already renders.

**Files:**
- Modify: `core/internal/api/api.go`

- [ ] **Step 1: Extend `geoEntry` with attribution fields**

In `core/internal/api/api.go`, replace the `geoEntry` struct with:

```go
// geoEntry is a top-blocked entry annotated with the country its server sits in
// and the company operating the domain (when it's a known tracker).
type geoEntry struct {
	Key         string   `json:"key"`
	Count       int64    `json:"count"`
	Country     string   `json:"country,omitempty"`
	CountryCode string   `json:"country_code,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	Categories  []string `json:"categories,omitempty"`
	Known       bool     `json:"known,omitempty"`
}
```

- [ ] **Step 2: Rename `withGeo` to `enrichTop` and add tracker lookup**

Replace the `withGeo` method with:

```go
// enrichTop annotates top-blocked entries with the server's country and the
// company operating the domain. Country fills in over a poll or two (the geo
// locator resolves in the background); attribution is immediate (a static lookup).
func (s *Server) enrichTop(entries []metrics.TopEntry) []geoEntry {
	out := make([]geoEntry, 0, len(entries))
	for _, e := range entries {
		ge := geoEntry{Key: e.Key, Count: e.Count}
		if s.geo != nil {
			if loc, ok := s.geo.Lookup(e.Key); ok {
				ge.Country, ge.CountryCode = loc.Name, loc.Code
			}
		}
		if a := s.tracker.Lookup(e.Key); a.Known {
			ge.Owner, ge.Categories, ge.Known = a.Owner, a.Categories, true
		}
		out = append(out, ge)
	}
	return out
}
```

Update the two call sites (both currently call `s.withGeo(blocked)`):
- In `handleToplists`: `"top_blocked": s.enrichTop(blocked)`
- In `buildReport`: `"top_blocked": s.enrichTop(blocked)`

- [ ] **Step 3: Enrich `/api/queries`**

Replace the body of `handleQueries` after the error check (`writeJSON(w, orEmpty(recs))` becomes the enriched version):

```go
func (s *Server) handleQueries(w http.ResponseWriter, r *http.Request) {
	limit := intParam(r, "limit", 100)
	var (
		recs []metrics.QueryRecord
		err  error
	)
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		recs, err = s.store.Search(q, limit)
	} else {
		recs, err = s.store.Recent(limit)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	// enrichedQuery embeds the raw record (capitalized JSON keys) and adds the
	// operating company when the domain is a known tracker.
	type enrichedQuery struct {
		metrics.QueryRecord
		Owner      string   `json:"owner,omitempty"`
		Categories []string `json:"categories,omitempty"`
		Known      bool     `json:"known,omitempty"`
	}
	out := make([]enrichedQuery, 0, len(recs))
	for _, rec := range recs {
		eq := enrichedQuery{QueryRecord: rec}
		if a := s.tracker.Lookup(rec.Name); a.Known {
			eq.Owner, eq.Categories, eq.Known = a.Owner, a.Categories, true
		}
		out = append(out, eq)
	}
	writeJSON(w, out)
}
```

- [ ] **Step 4: Verify build and tests**

Run: `cd core && go build ./... && go test ./...`
Expected: build succeeds; all packages `ok`.

- [ ] **Step 5: Commit**

```bash
git add core/internal/api/api.go
git commit -m "Enrich toplists and query log with company attribution"
```

---

## Task 8: Frontend API client — types + `trackers()`

**Files:**
- Modify: `app/src/api.ts`

- [ ] **Step 1: Add attribution fields to existing interfaces**

In `app/src/api.ts`, add to the `TopEntry` interface (after `country_code`):

```ts
  owner?: string; // operating company, e.g. "Google" (known trackers only)
  categories?: string[]; // e.g. ["Advertising"]
  known?: boolean; // true if the domain was attributed to a tracker entity
```

Add the same three fields to the `QueryRecord` interface (after `Reason`):

```ts
  owner?: string;
  categories?: string[];
  known?: boolean;
```

- [ ] **Step 2: Add the trackers response types**

In `app/src/api.ts`, after the `Toplists` interface, add:

```ts
export interface TrackerCompany {
  owner: string;
  parent?: string;
  categories?: string[];
  blocked: number;
  distinct_domains: number;
  examples: string[];
  prevalence: number;
  fingerprinting: boolean;
}

export interface PrivacyFactor {
  label: string;
  delta: number;
}

export interface TrackersResponse {
  score: number;
  factors: PrivacyFactor[];
  companies: TrackerCompany[];
}
```

- [ ] **Step 3: Add the client method**

In the `api` object (after the `toplists` line), add:

```ts
  trackers: (window = "24h") =>
    get<TrackersResponse>(`/api/trackers?window=${window}`),
```

- [ ] **Step 4: Typecheck**

Run: `cd app && npx tsc --noEmit`
Expected: no output, exit 0.

- [ ] **Step 5: Commit**

```bash
git add app/src/api.ts
git commit -m "Add frontend types + client for /api/trackers"
```

---

## Task 9: Dashboard UI — score card, "Who's Watching" panel, owner badges

**Files:**
- Create: `app/src/WhoIsWatching.tsx`
- Modify: `app/src/App.tsx`
- Modify: `app/src/styles.css`

- [ ] **Step 1: Create the components**

Create `app/src/WhoIsWatching.tsx`:

```tsx
import { useState } from "react";
import type { TrackersResponse } from "./api";

/// PrivacyScoreCard shows the 0–100 privacy score with a color band and an
/// expandable breakdown of the factors that reduced it. Click to toggle detail.
export function PrivacyScoreCard({ data }: { data?: TrackersResponse }) {
  const [open, setOpen] = useState(false);
  const score = data?.score;
  const band =
    score == null ? "" : score >= 80 ? "good" : score >= 50 ? "warn" : "bad";
  return (
    <div className={`card score ${band}`} onClick={() => setOpen((v) => !v)}>
      <div className="card-value">{score ?? "—"}</div>
      <div className="card-label">Privacy score</div>
      {open && data && data.factors.length > 0 && (
        <ul className="score-factors">
          {data.factors.map((f, i) => (
            <li key={i}>
              <span>{f.label}</span>
              <span className="count">{f.delta}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/// WhoIsWatchingPanel lists the companies profiling this machine, ranked by how
/// many of their requests were blocked, with category chips and example domains.
export function WhoIsWatchingPanel({ data }: { data?: TrackersResponse }) {
  return (
    <section className="panel">
      <h2>Who's watching you</h2>
      {!data || data.companies.length === 0 ? (
        <p className="empty">No trackers attributed yet.</p>
      ) : (
        <ol className="toplist">
          <li className="toplist-head">
            <span>Company</span>
            <span className="count">Blocked</span>
          </li>
          {data.companies.map((c) => (
            <li key={c.owner} className="company-row">
              <span>
                <span className="company-name">{c.owner}</span>
                {c.fingerprinting && (
                  <span className="chip fp" title="Flagged as a fingerprinter">
                    FP
                  </span>
                )}
                {(c.categories ?? []).map((cat) => (
                  <span key={cat} className="chip">
                    {cat}
                  </span>
                ))}
                <span className="company-domains">
                  {c.distinct_domains} domains · {c.examples.join(", ")}
                </span>
              </span>
              <span className="count">{c.blocked.toLocaleString()}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
```

- [ ] **Step 2: Wire state + fetch into `App.tsx`**

In `app/src/App.tsx`:

Add to the imports from `./api` — change the type import to include `TrackersResponse` (find the existing `import { ... } from "./api"` / type import and add `TrackersResponse`). If types are imported inline, add this near the top with the other imports:

```tsx
import type { TrackersResponse } from "./api";
import { PrivacyScoreCard, WhoIsWatchingPanel } from "./WhoIsWatching";
```

Add state (after the `tops` state on line ~56):

```tsx
  const [trackers, setTrackers] = useState<TrackersResponse | null>(null);
```

Update `refresh` to fetch trackers (replace the `Promise.all` block):

```tsx
  const refresh = useCallback(async () => {
    try {
      const [s, st, tp, tr] = await Promise.all([
        api.status(),
        api.stats(range),
        api.toplists(range),
        api.trackers(range),
      ]);
      setStatus(s);
      setStats(st);
      setTops(tp);
      setTrackers(tr);
      setError(null);
    } catch (e) {
      setError(
        "Can't reach the BottomlessHole daemon on 127.0.0.1:8353. Is it running?"
      );
    }
  }, [range]);
```

- [ ] **Step 3: Render the score card and panel**

In `app/src/App.tsx`, add the score card as the first child of the `<section className="cards">` block (before the `Queries` card):

```tsx
        <PrivacyScoreCard data={trackers ?? undefined} />
```

Add the panel after the `<div className="grid">…</div>` that holds the two `TopList`s (before `<NewDomainsPanel …/>`):

```tsx
      <WhoIsWatchingPanel data={trackers ?? undefined} />
```

- [ ] **Step 4: Add owner badge to `TopList` rows**

In `app/src/App.tsx`, in the `TopList` component, inside the clickable domain `<span className="mono">`, add the owner chip right after the domain name (after the `{onSelect ? (…) : (e.key)}` block, still inside the `mono` span):

```tsx
                {e.owner && (
                  <span className="chip owner" title={(e.categories ?? []).join(", ")}>
                    {e.owner}
                  </span>
                )}
```

- [ ] **Step 5: Add styles**

Append to `app/src/styles.css`:

```css
/* Privacy intelligence: score card, company panel, attribution chips. */
.cards { grid-template-columns: repeat(5, 1fr); }
.card.score { cursor: pointer; }
.card.score.good .card-value { color: var(--accent); }
.card.score.warn .card-value { color: #bf8700; }
.card.score.bad .card-value { color: var(--danger); }
.score-factors { list-style: none; padding: 8px 0 0; margin: 8px 0 0; border-top: 1px solid var(--border); }
.score-factors li { display: flex; justify-content: space-between; font-size: 11px; padding: 3px 0; }

.chip {
  display: inline-block; font-size: 10px; line-height: 1.4;
  padding: 1px 6px; margin-left: 6px; border-radius: 9px;
  background: rgba(46, 160, 67, 0.15); color: var(--accent); vertical-align: middle;
}
.chip.owner { background: rgba(31, 111, 235, 0.15); color: #1f6feb; }
.chip.fp { background: rgba(248, 81, 73, 0.18); color: var(--danger); }

.company-row { align-items: baseline; }
.company-name { font-weight: 600; }
.company-domains { display: block; color: var(--muted); font-size: 11px; margin-top: 2px; }
```

- [ ] **Step 6: Typecheck and build the frontend**

Run: `cd app && npx tsc --noEmit && npm run build`
Expected: typecheck clean; Vite build succeeds (a `dist/` is produced).

- [ ] **Step 7: Commit**

```bash
git add app/src/WhoIsWatching.tsx app/src/App.tsx app/src/styles.css
git commit -m "Add privacy-intelligence dashboard: score card, Who's Watching, badges"
```

---

## Task 10: Dataset build script, docs, and end-to-end verification

**Files:**
- Create: `core/cmd/trackerdb/main.go`
- Create: `scripts/build-tracker-db.sh`
- Modify: `README.md`

- [ ] **Step 1: Write the dataset compiler**

Create `core/cmd/trackerdb/main.go`:

```go
// Command trackerdb compiles a local DuckDuckGo Tracker Radar checkout into the
// compact tracker_db.json embedded by the tracker package.
//
// Usage: go run ./cmd/trackerdb <tracker-radar-dir> <out.json>
package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// radarFile is the subset of a Tracker Radar per-domain JSON file we read.
type radarFile struct {
	Domain string `json:"domain"`
	Owner  struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
	} `json:"owner"`
	Prevalence     float64  `json:"prevalence"`
	Fingerprinting int      `json:"fingerprinting"` // 0..3 in the dataset
	Categories     []string `json:"categories"`
}

// entry mirrors tracker.entry (kept separate: this is a standalone tool).
type entry struct {
	Owner          string   `json:"owner"`
	Parent         string   `json:"parent"`
	Categories     []string `json:"categories"`
	Prevalence     float64  `json:"prevalence"`
	Fingerprinting bool     `json:"fingerprinting"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: trackerdb <tracker-radar-dir> <out.json>")
		os.Exit(2)
	}
	root, out := os.Args[1], os.Args[2]
	domainsDir := filepath.Join(root, "domains")

	compiled := map[string]entry{}
	err := filepath.WalkDir(domainsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rf radarFile
		if err := json.Unmarshal(raw, &rf); err != nil {
			return nil // skip malformed files rather than abort
		}
		if rf.Domain == "" {
			return nil
		}
		owner := rf.Owner.DisplayName
		if owner == "" {
			owner = rf.Owner.Name
		}
		compiled[rf.Domain] = entry{
			Owner:          owner,
			Parent:         rf.Owner.Name,
			Categories:     rf.Categories,
			Prevalence:     rf.Prevalence,
			Fingerprinting: rf.Fingerprinting >= 1,
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "walk:", err)
		os.Exit(1)
	}

	f, err := os.Create(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "create:", err)
		os.Exit(1)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	if err := enc.Encode(compiled); err != nil {
		fmt.Fprintln(os.Stderr, "encode:", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d entries to %s\n", len(compiled), out)
}
```

- [ ] **Step 2: Verify the compiler builds**

Run: `cd core && go build ./cmd/trackerdb`
Expected: no output, exit 0. (Delete the stray `trackerdb` binary if one is produced: `rm -f trackerdb`.)

- [ ] **Step 3: Write the refresh script**

Create `scripts/build-tracker-db.sh`:

```bash
#!/usr/bin/env bash
# Regenerate core/internal/tracker/tracker_db.json from DuckDuckGo Tracker Radar.
# The compiled file is checked into the repo and embedded into the daemon binary,
# so this only needs re-running to refresh the dataset (then rebuild the daemon).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "Cloning DuckDuckGo Tracker Radar (shallow)…"
git clone --depth 1 https://github.com/duckduckgo/tracker-radar.git "$TMP/tracker-radar"

OUT="$REPO_ROOT/core/internal/tracker/tracker_db.json"
echo "Compiling → $OUT"
( cd "$REPO_ROOT/core" && go run ./cmd/trackerdb "$TMP/tracker-radar" "$OUT" )

echo "Done. Rebuild the daemon (make build / go build) to embed the refreshed dataset."
```

Make it executable:

```bash
chmod +x scripts/build-tracker-db.sh
```

- [ ] **Step 4: Document the feature**

Add a short section to `README.md` (place it near the existing feature/observability docs):

```markdown
## Privacy intelligence

Beyond blocking, BottomlessHole attributes domains to the **companies** behind
them (via an embedded [DuckDuckGo Tracker Radar](https://github.com/duckduckgo/tracker-radar)
dataset, Apache-2.0). The dashboard shows:

- a **"Who's Watching You"** panel — the companies profiling this machine, ranked;
- **company/category badges** on the top-blocked and query-log lists;
- a transparent **privacy score** (0–100) with an explainable breakdown — it
  penalizes known trackers still reaching the machine via *allowed* queries.

Attribution is read-time only; it never touches DNS resolution. Unknown/long-tail
domains simply show no badge.

**Refresh the dataset:** `./scripts/build-tracker-db.sh` (re-compiles
`core/internal/tracker/tracker_db.json`), then rebuild the daemon binary.
```

- [ ] **Step 5: Full build + test (required)**

Run the whole suite:

```bash
cd core && go build ./... && go test ./...
```
Expected: build succeeds; every package `ok`. Also build the daemon binary to confirm the embed compiles into it:

```bash
cd core && go build -o ../bin/bottomlesshole .
```
Expected: no output, exit 0.

- [ ] **Step 5b: Live smoke test (optional — mind the deployed daemon)**

> ⚠️ A production daemon is already running as a root LaunchDaemon and **owns `:53` and `:8353`** on this machine. A second `bottomlesshole` process will fail to bind, and curling `127.0.0.1:8353` hits the *old* binary (no `/api/trackers` → 404). So a live check requires actually deploying the new build. Do this only when you're ready to update the live daemon:

```bash
# From the repo root, after building bin/bottomlesshole above:
sudo scripts/install-daemon.sh          # redeploy + reload the LaunchDaemon
curl -s '127.0.0.1:8353/api/trackers?window=24h' | head -c 400
```
Expected: JSON with `"score"`, `"factors"`, `"companies"` keys (companies may be empty on a fresh DB — the shape is what matters). If you're not ready to touch the live daemon, skip this — `go test ./...` already covers the logic.

- [ ] **Step 6: Commit**

```bash
git add core/cmd/trackerdb/main.go scripts/build-tracker-db.sh README.md
git commit -m "Add tracker dataset build script + docs"
```

---

## Done

When all tasks are green:

```bash
cd core && go test ./... && cd ../app && npx tsc --noEmit
```

Then follow the finishing-a-development-branch flow (merge/PR). To deploy the new
daemon: `sudo scripts/install-daemon.sh` after building `bin/bottomlesshole`.

## Self-review notes (already applied)

- **Spec coverage:** `tracker` package + eTLD+1 (Task 2); `go:embed` dataset (Task 3);
  decorate `/api/toplists` + `/api/queries` (Task 7); new `/api/trackers` (Task 6);
  company rollup (Task 5); transparent privacy score with factors (Task 4);
  score card + "Who's Watching" panel + badges (Task 9); DNS fast path untouched
  (enrichment is read-time only, Tasks 6–7); graceful degradation (`Default` +
  nil-safe `Lookup`, Tasks 2–3); build script (Task 10); tests per repo conventions.
- **Deferred (per spec non-goals):** per-app attribution, company trends in rollups,
  weekly digest, new-tracker alerts. Not in this plan by design.
- **Resolved spec open item:** no external-override config key — always embedded.
