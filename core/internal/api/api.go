// Package api exposes the local HTTP API consumed by the desktop app.
package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prasta1/bottomlesshole/core/internal/blocklist"
	"github.com/prasta1/bottomlesshole/core/internal/geo"
	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/rules"
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
)

// DNSController is the subset of the DNS server the API drives.
type DNSController interface {
	Pause(time.Duration)
	Resume()
	Paused() bool
}

// Updater is the subset of the blocklist updater the API needs.
type Updater interface {
	Status() []blocklist.SourceStatus
	UpdateOnce(context.Context) error
}

// Server hosts the HTTP API.
type Server struct {
	store   *metrics.Store
	updater Updater
	engine  *blocklist.Engine
	dns     DNSController
	rules   *rules.Store
	geo     *geo.Locator
	tracker *tracker.Classifier
	version string

	http *http.Server
}

// New builds the API server.
func New(addr string, store *metrics.Store, updater Updater, engine *blocklist.Engine, dns DNSController, ruleStore *rules.Store, locator *geo.Locator, classifier *tracker.Classifier, version string) *Server {
	s := &Server{
		store: store, updater: updater, engine: engine,
		dns: dns, rules: ruleStore, geo: locator, tracker: classifier, version: version,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/stats", s.handleStats)
	mux.HandleFunc("GET /api/queries", s.handleQueries)
	mux.HandleFunc("GET /api/domain", s.handleDomain)
	mux.HandleFunc("GET /api/new-domains", s.handleNewDomains)
	mux.HandleFunc("GET /api/toplists", s.handleToplists)
	mux.HandleFunc("GET /api/trackers", s.handleTrackers)
	mux.HandleFunc("GET /api/report", s.handleReport)
	mux.HandleFunc("GET /api/insights", s.handleInsights)
	mux.HandleFunc("GET /api/export", s.handleExport)
	mux.HandleFunc("GET /api/blocklists", s.handleBlocklists)
	mux.HandleFunc("POST /api/blocklists/update", s.handleBlocklistUpdate)
	mux.HandleFunc("GET /api/rules", s.handleRulesList)
	mux.HandleFunc("POST /api/rules", s.handleRulesAdd)
	mux.HandleFunc("DELETE /api/rules/{id}", s.handleRulesDelete)
	mux.HandleFunc("POST /api/control/pause", s.handlePause)
	mux.HandleFunc("POST /api/control/resume", s.handleResume)

	s.http = &http.Server{Addr: addr, Handler: cors(mux)}
	return s
}

// ListenAndServe blocks serving the API.
func (s *Server) ListenAndServe() error { return s.http.ListenAndServe() }

// Shutdown gracefully stops the API server.
func (s *Server) Shutdown(ctx context.Context) error { return s.http.Shutdown(ctx) }

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"version":              s.version,
		"paused":               s.dns.Paused(),
		"blocked_domain_count": s.engine.BlockedCount(),
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	window := windowParam(r, 24*time.Hour)
	summary, err := s.store.Summary(window)
	if err != nil {
		writeErr(w, err)
		return
	}
	series, err := s.store.Series(window, seriesStep(window))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"summary": summary, "series": orEmpty(series)})
}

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

// handleDomain returns a single domain's history: totals, per-day series, recent
// hits, and (if known) the country its server sits in.
func (s *Server) handleDomain(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	window := windowParam(r, 30*24*time.Hour)
	total, blocked, series, err := s.store.DomainStats(name, window)
	if err != nil {
		writeErr(w, err)
		return
	}
	recent, err := s.store.DomainRecent(name, 20)
	if err != nil {
		writeErr(w, err)
		return
	}
	resp := map[string]any{
		"name":    name,
		"total":   total,
		"blocked": blocked,
		"series":  orEmpty(series),
		"recent":  orEmpty(recent),
	}
	if s.geo != nil {
		if loc, ok := s.geo.Lookup(name); ok {
			resp["country"], resp["country_code"] = loc.Name, loc.Code
		}
	}
	writeJSON(w, resp)
}

// handleNewDomains lists domains first seen within the last ?days (default 7),
// newest first, annotated with the server's country.
func (s *Server) handleNewDomains(w http.ResponseWriter, r *http.Request) {
	days := intParam(r, "days", 7)
	limit := intParam(r, "limit", 50)
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	list, err := s.store.NewDomains(since, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	type entry struct {
		metrics.NewDomain
		Country     string `json:"country,omitempty"`
		CountryCode string `json:"country_code,omitempty"`
	}
	out := make([]entry, 0, len(list))
	for _, d := range list {
		e := entry{NewDomain: d}
		if s.geo != nil {
			if loc, ok := s.geo.Lookup(d.Name); ok {
				e.Country, e.CountryCode = loc.Name, loc.Code
			}
		}
		out = append(out, e)
	}
	writeJSON(w, out)
}

func (s *Server) handleToplists(w http.ResponseWriter, r *http.Request) {
	window := windowParam(r, 24*time.Hour)
	limit := intParam(r, "limit", 10)
	blocked, err := s.store.TopBlocked(window, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	clients, err := s.store.TopClients(window, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"top_blocked": s.enrichTop(blocked), "top_clients": orEmpty(clients)})
}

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

func (s *Server) handleBlocklists(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, orEmpty(s.updater.Status()))
}

func (s *Server) handleBlocklistUpdate(w http.ResponseWriter, r *http.Request) {
	if err := s.updater.UpdateOnce(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "blocked_domain_count": s.engine.BlockedCount()})
}

func (s *Server) handleRulesList(w http.ResponseWriter, _ *http.Request) {
	list, err := s.rules.List()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, orEmpty(list))
}

func (s *Server) handleRulesAdd(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind    string `json:"kind"` // "allow" | "block"
		Pattern string `json:"pattern"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	kind := blocklist.KindAllow
	if body.Kind == "block" {
		kind = blocklist.KindBlock
	}
	pattern := normalizeRulePattern(body.Pattern)
	if pattern == "" {
		http.Error(w, "pattern required", http.StatusBadRequest)
		return
	}
	rule, err := s.rules.Add(kind, pattern)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, rule)
}

func (s *Server) handleRulesDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if err := s.rules.Delete(id); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	// Optional ?seconds=N; absent means indefinite.
	secs := intParam(r, "seconds", 0)
	s.dns.Pause(time.Duration(secs) * time.Second)
	writeJSON(w, map[string]any{"paused": true})
}

func (s *Server) handleResume(w http.ResponseWriter, _ *http.Request) {
	s.dns.Resume()
	writeJSON(w, map[string]any{"paused": false})
}

// handleReport returns a consolidated digest for the window: summary, activity
// series, top blocked (geo-annotated), and domains first seen in the window.
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	rep, err := s.buildReport(windowParam(r, 30*24*time.Hour))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, rep)
}

// handleInsights returns the trends digest for the Insights tab: daily activity
// series (rollup-backed, so it spans beyond raw retention), the retry-storm
// toplist (blocked domains ranked by how hard clients re-query them), and the
// hour-of-day rhythm profile (raw-log only, so capped at raw retention).
func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	window := windowParam(r, 30*24*time.Hour)
	series, err := s.store.Series(window, seriesStep(window))
	if err != nil {
		writeErr(w, err)
		return
	}
	storms, err := s.store.TopBlocked(window, 15)
	if err != nil {
		writeErr(w, err)
		return
	}
	hourly, err := s.store.HourlyProfile(window)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, map[string]any{
		"window":       window.String(),
		"series":       orEmpty(series),
		"retry_storms": orEmpty(storms),
		"hourly":       orEmpty(hourly),
	})
}

// handleExport downloads the window's data as a file: format=csv gives the daily
// series; anything else gives the full JSON report.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	window := windowParam(r, 30*24*time.Hour)
	if r.URL.Query().Get("format") == "csv" {
		series, err := s.store.Series(window, seriesStep(window))
		if err != nil {
			writeErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="bottomlesshole-daily.csv"`)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"date", "total", "blocked"})
		for _, b := range series {
			_ = cw.Write([]string{
				time.Unix(b.Time, 0).UTC().Format("2006-01-02"),
				strconv.FormatInt(b.Total, 10),
				strconv.FormatInt(b.Blocked, 10),
			})
		}
		cw.Flush()
		return
	}
	rep, err := s.buildReport(window)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="bottomlesshole-report.json"`)
	_ = json.NewEncoder(w).Encode(rep)
}

// buildReport assembles the digest shared by /api/report and the JSON export.
func (s *Server) buildReport(window time.Duration) (map[string]any, error) {
	summary, err := s.store.Summary(window)
	if err != nil {
		return nil, err
	}
	series, err := s.store.Series(window, seriesStep(window))
	if err != nil {
		return nil, err
	}
	blocked, err := s.store.TopBlocked(window, 20)
	if err != nil {
		return nil, err
	}
	newd, err := s.store.NewDomains(time.Now().Add(-window).Unix(), 50)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"window":      window.String(),
		"summary":     summary,
		"series":      orEmpty(series),
		"top_blocked": s.enrichTop(blocked),
		"new_domains": orEmpty(newd),
	}, nil
}

// --- helpers ---

// orEmpty returns a non-nil slice so JSON list endpoints marshal to `[]` rather
// than `null` (a nil Go slice encodes as null, which breaks clients that expect
// an array — e.g. the dashboard's `rules.length`).
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("json encode failed", "err", err)
	}
}

func writeErr(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func windowParam(r *http.Request, def time.Duration) time.Duration {
	if v := r.URL.Query().Get("window"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func intParam(r *http.Request, name string, def int) int {
	if v := r.URL.Query().Get(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// normalizeRulePattern turns user input into a bare-domain pattern: it strips a
// URL scheme, path, userinfo, and port — the common result of pasting a full URL
// like "https://e.example.com/" — while leaving *.wildcard and /regex/ patterns
// untouched. Returns "" when there is no host part.
func normalizeRulePattern(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "/") && strings.HasSuffix(p, "/") && len(p) > 2 {
		return p // regex, used verbatim
	}
	if i := strings.Index(p, "://"); i >= 0 {
		p = p[i+3:] // drop scheme
	}
	if i := strings.IndexAny(p, "/?#"); i >= 0 {
		p = p[:i] // drop path/query/fragment
	}
	wild := ""
	if strings.HasPrefix(p, "*.") {
		wild, p = "*.", p[2:] // preserve wildcard prefix
	}
	if i := strings.LastIndexByte(p, '@'); i >= 0 {
		p = p[i+1:] // drop userinfo
	}
	if i := strings.IndexByte(p, ':'); i >= 0 {
		p = p[:i] // drop port
	}
	return wild + strings.ToLower(strings.TrimSuffix(p, "."))
}

func seriesStep(window time.Duration) time.Duration {
	switch {
	case window <= time.Hour:
		return time.Minute
	case window <= 24*time.Hour:
		return time.Hour
	default:
		return 24 * time.Hour
	}
}

// cors allows the Tauri dev frontend (and packaged app) to call the local API.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
