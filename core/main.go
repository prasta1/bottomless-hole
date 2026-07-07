// Command bottomlesshole runs the DNS ad-sinkhole daemon: it serves DNS on the
// configured address, blocks ad/tracker domains, forwards clean queries over
// DoH, records metrics, and exposes a local HTTP API for the desktop app.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/prasta1/bottomlesshole/core/internal/api"
	"github.com/prasta1/bottomlesshole/core/internal/blocklist"
	"github.com/prasta1/bottomlesshole/core/internal/config"
	"github.com/prasta1/bottomlesshole/core/internal/dnsserver"
	"github.com/prasta1/bottomlesshole/core/internal/geo"
	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/resolver"
	"github.com/prasta1/bottomlesshole/core/internal/rules"
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
)

// version is overridable at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	debug := flag.Bool("debug", false, "enable debug logging")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(filepath.Dir(cfg.Storage.DBPath), 0o755); err != nil {
		slog.Error("create data dir", "err", err)
		os.Exit(1)
	}

	// Metrics store.
	store, err := metrics.Open(cfg.Storage.DBPath, cfg.Storage.QueryRetention, cfg.Storage.HistoryRetention)
	if err != nil {
		slog.Error("open metrics store", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	// Blocklist engine + user rules.
	engine := blocklist.NewEngine()
	ruleStore, err := rules.Open(cfg.Storage.DBPath, engine)
	if err != nil {
		slog.Error("open rules store", "err", err)
		os.Exit(1)
	}
	defer ruleStore.Close()

	// Upstream resolver + DNS server.
	zones := make([]resolver.ForwardZone, 0, len(cfg.Upstream.ForwardZones))
	for _, z := range cfg.Upstream.ForwardZones {
		zones = append(zones, resolver.ForwardZone{Zone: z.Zone, Servers: z.Servers})
	}
	res := resolver.New(cfg.Upstream.DoH, zones, cfg.Upstream.CacheSize)
	dnsSrv := dnsserver.New(engine, res, store, cfg.DNS.BlockMode)

	// Geolocation for blocked domains (optional; disabled if the DB is absent).
	locator := geo.New(cfg.Geo.DBPath, res)

	// Tracker attribution for the privacy-intelligence view (embedded dataset).
	classifier := tracker.Default()

	// Blocklist updater.
	updater := blocklist.NewUpdater(engine, cfg.Blocklists)

	// HTTP API.
	apiSrv := api.New(cfg.API.Listen, store, updater, engine, dnsSrv, ruleStore, locator, classifier, version)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Background workers.
	go updater.Run(ctx)
	go maintenanceLoop(ctx, store)
	go func() {
		if err := apiSrv.ListenAndServe(); err != nil && ctx.Err() == nil {
			slog.Error("api server", "err", err)
		}
	}()
	go func() {
		if err := dnsSrv.ListenAndServe(cfg.DNS.Listen); err != nil && ctx.Err() == nil {
			slog.Error("dns server", "err", err)
			stop()
		}
	}()

	slog.Info("bottomlesshole started", "version", version,
		"dns", cfg.DNS.Listen, "api", cfg.API.Listen)

	<-ctx.Done()
	slog.Info("shutting down")

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dnsSrv.Shutdown(shutCtx)
	_ = apiSrv.Shutdown(shutCtx)
}

// maintenanceLoop rolls completed days into the daily rollup tables, then prunes
// the raw query log and old rollups. It runs once at startup (so trend history is
// available immediately) and hourly thereafter. Rollup runs before Prune so no
// day is lost to pruning.
func maintenanceLoop(ctx context.Context, store *metrics.Store) {
	maintain := func() {
		if err := store.Rollup(ctx); err != nil {
			slog.Debug("rollup failed", "err", err)
		}
		if err := store.Prune(ctx); err != nil {
			slog.Debug("prune failed", "err", err)
		}
		if err := store.PruneRollups(ctx); err != nil {
			slog.Debug("prune rollups failed", "err", err)
		}
	}
	maintain()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			maintain()
		}
	}
}
