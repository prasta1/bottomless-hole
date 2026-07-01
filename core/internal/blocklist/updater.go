package blocklist

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/prasta1/bottomlesshole/core/internal/bootstrap"
	"github.com/prasta1/bottomlesshole/core/internal/config"
)

// SourceStatus is the last-known state of one blocklist source, surfaced via the API.
type SourceStatus struct {
	Name       string    `json:"name"`
	URL        string    `json:"url"`
	Format     string    `json:"format"`
	Enabled    bool      `json:"enabled"`
	LastUpdate time.Time `json:"last_update"`
	DomainsAdd int       `json:"domains_added"`
	Err        string    `json:"error,omitempty"`
}

// Updater fetches configured sources on a timer and swaps the engine's block set.
type Updater struct {
	engine   *Engine
	sources  []config.BlocklistSource
	interval time.Duration
	client   *http.Client

	mu     sync.RWMutex
	status []SourceStatus
}

// NewUpdater constructs an Updater.
func NewUpdater(engine *Engine, cfg config.BlocklistsConfig) *Updater {
	return &Updater{
		engine:   engine,
		sources:  cfg.Sources,
		interval: cfg.UpdateInterval,
		// Fetch source hostnames via bootstrap DNS, not the system resolver
		// (which is this daemon once system DNS points here).
		client: bootstrap.HTTPClient(60 * time.Second),
	}
}

// Run performs an initial update, then refreshes on the configured interval
// until ctx is cancelled.
func (u *Updater) Run(ctx context.Context) {
	if err := u.UpdateOnce(ctx); err != nil {
		slog.Error("initial blocklist update failed", "err", err)
	}
	t := time.NewTicker(u.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := u.UpdateOnce(ctx); err != nil {
				slog.Error("blocklist update failed", "err", err)
			}
		}
	}
}

// UpdateOnce fetches every enabled source, rebuilds the block set, and swaps it in.
func (u *Updater) UpdateOnce(ctx context.Context) error {
	start := time.Now()
	domains := make(map[string]struct{}, 1<<20)
	statuses := make([]SourceStatus, 0, len(u.sources))

	for _, src := range u.sources {
		st := SourceStatus{
			Name: src.Name, URL: src.URL, Format: src.Format, Enabled: src.Enabled,
		}
		if !src.Enabled {
			statuses = append(statuses, st)
			continue
		}
		n, err := u.fetchInto(ctx, domains, src)
		st.LastUpdate = time.Now()
		st.DomainsAdd = n
		if err != nil {
			st.Err = err.Error()
			slog.Warn("blocklist source failed", "name", src.Name, "err", err)
		} else {
			slog.Info("blocklist source loaded", "name", src.Name, "added", n)
		}
		statuses = append(statuses, st)
	}

	u.engine.SwapSet(NewSet(domains))
	u.mu.Lock()
	u.status = statuses
	u.mu.Unlock()

	slog.Info("blocklist update complete",
		"total_domains", len(domains), "took", time.Since(start).Round(time.Millisecond))
	return nil
}

func (u *Updater) fetchInto(ctx context.Context, dst map[string]struct{}, src config.BlocklistSource) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "BottomlessHole/0.1")
	resp, err := u.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	// TODO: persist to cache_dir with ETag/If-Modified-Since to avoid re-downloading.
	return parseInto(dst, io.LimitReader(resp.Body, 256<<20), src.Format), nil
}

// Status returns a snapshot of per-source status for the API.
func (u *Updater) Status() []SourceStatus {
	u.mu.RLock()
	defer u.mu.RUnlock()
	out := make([]SourceStatus, len(u.status))
	copy(out, u.status)
	return out
}
