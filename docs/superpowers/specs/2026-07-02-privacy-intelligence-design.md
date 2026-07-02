# BottomlessHole — Privacy Intelligence ("the sinkhole with a brain")

- **Date:** 2026-07-02
- **Status:** Approved design, ready for implementation planning
- **Scope:** A — Enrichment layer (MVP). Designed so the larger "insight product" (B) drops in later.

## Context & motivation

BottomlessHole today is a local DNS ad-sinkhole for macOS: a Go daemon that blocks
ad/tracker domains and a Tauri dashboard that reads its API. The question this design
answers is *which direction the project should grow*: a broad "network connectivity
tool" vs. staying a focused sinkhole.

Decisions reached during brainstorming:

- **Motivation:** product ambition — this could be genuinely useful to other people and
  worth shipping/sharing.
- **Audience:** a blend of technical tinkerers (privacy-conscious macOS power users) and
  everyday Mac users who just want peace of mind. This is the "beloved indie Mac utility"
  niche (Little Snitch / TripMode / iStat Menus): approachable enough that a normal person
  installs it, deep enough that tinkerers stay.
- **Wedge:** *privacy intelligence* — "the sinkhole with a brain." Everyone blocks; almost
  nobody explains. We differentiate on **insight**, not more blocking.
- **Scope for this cycle:** company-level attribution and reporting, built entirely on the
  DNS query log we already collect. **Per-app attribution is explicitly deferred to Phase 2.**

### The architectural reality this design respects

Enrichment must never touch the DNS hot path or require new privileges. The daemon
already owns all data and exposes a read-only HTTP API; the app is a viewer. This feature
lives entirely inside that boundary: new read-time enrichment in the daemon, new read
endpoints, new dashboard panels. No schema migration is required for the core feature.

## Goals

1. Attribute each domain to the **company** behind it (`doubleclick.net` → Google) and its
   **categories** (Advertising, Analytics, Fingerprinting, …).
2. Surface a **"Who's Watching You"** view: the companies profiling this machine, ranked.
3. Show a single, **transparent privacy score** with an explainable breakdown.
4. Decorate the domain lists the dashboard already renders with company/category badges.
5. Reuse existing data and the existing `internal/geo` enrichment pattern; ship fast; keep
   the single-binary deployment story intact.

## Non-goals (this cycle)

- **Per-app attribution** (which macOS process made a request). Requires a socket→PID
  subsystem; deferred to Phase 2. See "Future direction."
- Company **trends over 30/60 days**, weekly **privacy digest**, and **new-tracker alerts**.
  These are the "insight product" (Scope B) and are purely additive on top of this design.
- Any change to blocking behavior, the DNS resolver, or the config/deploy model beyond a
  single optional config key.

## Architecture

### New package: `core/internal/tracker`

Sibling to `internal/geo`, same spirit. One job: *given a domain, tell me who's behind it.*

```go
// Attribution is what we know about the entity behind a domain.
type Attribution struct {
    Owner          string   // "Google", "Meta" — display name of the company
    Parent         string   // top parent entity, when the dataset nests it
    Categories     []string // ["Advertising","Analytics"]
    Prevalence     float64  // 0..1, how much of the web this entity sees
    Fingerprinting bool     // dataset flags this entity as a fingerprinter
    Known          bool     // false = not in dataset (long-tail domain)
}

type Classifier struct { /* in-memory map, built once at startup */ }

// Lookup walks domain up to its registrable domain (eTLD+1) via publicsuffix,
// then hits the in-memory map. Pure, synchronous, no network I/O.
func (c *Classifier) Lookup(domain string) Attribution
```

Lookup for `securepubads.g.doubleclick.net` walks up to `doubleclick.net` via
`golang.org/x/net/publicsuffix` (already an indirect module dependency — promote to
direct), then maps → Google. Simpler than geo, which resolves an IP first. Unknown domains
return `Known: false` and the UI shows them plainly.

### Dataset: DuckDuckGo Tracker Radar, embedded

[DuckDuckGo Tracker Radar](https://github.com/duckduckgo/tracker-radar) (Apache-2.0) maps
a few thousand tracker domains → owning company, categories, prevalence, and fingerprinting
flags. It turns "curate a taxonomy of the internet by hand" (impossible) into "ship a JSON
file and look things up" (a weekend).

**Packaging decision — `go:embed` a compiled map, not an external file** (diverges from geo
on purpose):

| | geo (external MMDB) | tracker (embedded) |
|---|---|---|
| Size | large (country IP ranges) | small (~few thousand entities) |
| License | separate DB-IP terms | Apache-2.0 (embeddable) |
| Install | ships as a data file | baked into the binary |

The daemon deploys as a single binary at `/usr/local/bottomlesshole/`. Embedding keeps that
story intact — no second file to install, no "dataset absent" state to babysit for the core
feature. `//go:embed tracker_db.json` bakes the compiled map into the binary at build time.

- `scripts/build-tracker-db.sh` (mirroring how blocklists are fetched) compiles DuckDuckGo's
  raw Tracker Radar repo down to one compact `tracker_db.json`, checked into the repo.
- An **optional** config key can still point at an external override file for advanced users,
  defaulting to empty (use embedded). This mirrors `GeoConfig.DBPath` but is not required.

## API changes

All read-only, consistent with the daemon-owns-data / app-is-a-viewer boundary.

### 1. Decorate existing endpoints

`/api/toplists` and `/api/queries` gain optional per-domain fields:

```json
{ "name": "securepubads.g.doubleclick.net", "count": 412,
  "owner": "Google", "categories": ["Advertising"], "known": true }
```

Unknown/long-tail domains omit `owner` (`known: false`). This puts a company badge on every
row the dashboard already displays.

### 2. New endpoint: `GET /api/trackers?window=24h`

"Who's watching you." Reuses `metrics.TopBlocked` (with a generous limit, ~500), enriches
each domain via the `Classifier`, and rolls up **by company** in Go (the `score`/`delta`
numbers below are illustrative; see "Privacy score" for the actual formula):

```json
{ "score": 82,
  "factors": [
    {"label": "Google reachable (allowed, high prevalence)", "delta": -8},
    {"label": "1 fingerprinter allowed", "delta": -5} ],
  "companies": [
    {"owner":"Google","categories":["Advertising","Analytics"],
     "blocked":9821,"distinct_domains":34,
     "examples":["doubleclick.net","google-analytics.com"],
     "prevalence":0.82} ] }
```

**Honest limitation:** the rollup covers the **top ~500 blocked domains**, not the entire
log. For the companies that matter (Google/Meta/Amazon), their domains *are* the top
blocked, so this captures ~all their volume. The cap is documented in code and surfaced in
the UI copy rather than hidden.

## Privacy score

A sinkhole blocks ~everything on its lists, so "% blocked" sits near 100 and is boring. The
meaningful question is: *of the trackers that tried, which are still getting through?*

- Start at **100**.
- For each distinct **known-tracker company with an *allowed* (not blocked) query** in the
  window — i.e. still reaching this machine, often via a whitelist entry or a domain on no
  list — subtract a penalty:
  `penalty = base + round(prevalence × prevWeight) + (fingerprinting ? fpBonus : 0)`
- `score = clamp(100 − Σ penalties, 0, 100)`.
- **Always return the factor breakdown** so the number is explainable, never a black box.

Starting (tunable) weights, kept in one place: `base = 4`, `prevWeight = 6`, `fpBonus = 4`.

This rewards a well-tuned blocklist and whitelist hygiene: whitelisting a known fingerprinter
visibly dings the score — useful signal. The score is inherently a heuristic; the design
choice that matters is making it **transparent** (show the math) rather than **authoritative**
(a mystery number).

## Dashboard UI

The frontend is a single `App.tsx` (~904 lines) built from stacked `<section className="panel">`
components (`TopList`, `NewDomainsPanel`, `RulesPanel`, …) with a typed client in `api.ts`.
The new work slots into that pattern and respects the existing macOS HIG polish.

- **Privacy score** — a prominent card near the existing top `cards` row: the 0–100 number
  with a color band, click-to-expand showing the factor breakdown.
- **"Who's Watching" panel** — a new `<section className="panel">` mirroring `TopList`: top
  companies, each with category chips, blocked count, distinct-domain count, example domains,
  and a prevalence bar.
- **Company badges in existing lists** — `TopList` and query-log rows get a small owner chip
  + category, so attribution appears everywhere domains are already listed.
- **Targeted hygiene:** `App.tsx` is already ~904 lines. The new panel + score card go in
  their own component file(s), with new types/calls added to `api.ts`. This is the only
  structural change — no unrelated refactoring.

## Error handling

Only at genuine boundaries, per project preference.

- **The DNS fast path stays untouched.** The `Classifier` is invoked *only at API read time*,
  never per-DNS-query — so enrichment can never slow or break name resolution. This is the
  single most important safety property.
- **Dataset degradation:** if the embedded `tracker_db.json` fails to parse at startup, the
  `Classifier` reports everything as `Known: false`; the daemon serves DNS normally and the
  UI simply shows no badges. Same graceful philosophy as geo.
- **Lookup edge cases:** odd TLDs / unparseable names fall through `publicsuffix` to
  "unknown," never panic.
- **Frontend:** reuses the existing `error`/`toast` state. If `/api/trackers` fails, the
  panel is simply absent — no new error UI.

## Testing

Matches the repo: Go unit tests exist (`store_test.go`, `api_test.go`, `blocklist_test.go`);
no frontend suite exists, so none is added there (manual verification via the running app).

- **`tracker` package:** `doubleclick.net` → Google; subdomain walks up
  (`x.y.doubleclick.net` → Google); unknown → `Known: false`; garbage input is safe. Uses a
  small fixture dataset, not the full embedded file.
- **Score function:** pure function; deterministic input → expected score and factors.
- **`/api/trackers` handler:** follows the `api_test.go` pattern — seed the metrics store with
  blocked queries, assert the company rollup and score shape.

## Future direction (out of scope, recorded for continuity)

- **Phase 2 — per-app attribution.** Map each DNS query to the originating macOS process via
  socket→PID correlation (proc APIs / EndpointSecurity). Inherently lossy (cached/UDP queries
  never reach the daemon), which is why it is deferred. The roadmap in `ARCHITECTURE.md`
  already anticipates this.
- **Scope B — insight product.** Fold owner/category into the daily rollups for company
  trends over 30/60 days; a generated weekly privacy digest; new-tracker alerts (cashing in
  deferred GitHub issue #3). All additive on top of this design.

## Open / tunable items

- Exact penalty weights for the privacy score (`base`, `prevWeight`, `fpBonus`) — start with
  the values above, tune against real data.
- The top-N cap (~500) for the `/api/trackers` rollup — revisit if a busy machine shows
  companies being clipped.
- Whether the optional external-override config key is worth shipping in v1 or deferred.
