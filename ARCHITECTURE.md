# BottomlessHole — Architecture

## Goals

1. **System-wide** ad/tracker blocking on a single macOS machine (every app, not one browser).
2. **Block before launch** — reject at DNS resolution so the ad host never resolves.
3. **Stealthy** — no page injection, no extension fingerprint; blocks look like network failures.
4. **Pi-hole-class feature set** — auto-updated blocklists, whitelisting, metrics, pause.
5. **Encrypted upstream** so clean lookups aren't leaked to the local network / ISP.

## Why a desktop daemon and not a Chrome extension

| Concern            | Chrome extension (MV3)                  | Local DNS daemon (this project)          |
|--------------------|-----------------------------------------|------------------------------------------|
| Scope              | Chrome only                             | Whole OS: all browsers + native apps     |
| "Before launched"  | Blocks HTTP request after JS evaluates  | Blocks at name resolution                |
| Detectability      | DOM/CSS injection is fingerprintable    | No injection — looks like network failure|
| Blocklist size     | `declarativeNetRequest` rule caps       | Millions of domains in RAM               |

A browser extension is only strictly better at **cosmetic filtering** (hiding blank ad
slots, blocking first-party ads on the content domain). That's a possible future add-on
layer, not the core.

## Components

### `core/` — Go daemon
Single static binary, run under `launchd` as a `LaunchDaemon` (root, so it can bind :53).

- **`internal/dns`** — DNS server (`miekg/dns`). Per query: normalize name → check
  matcher → if blocked, answer `0.0.0.0` / `::` (or NXDOMAIN, configurable); else forward
  upstream. Every query is recorded to metrics.
- **`internal/blocklist`** — the matcher (exact + subdomain + wildcard + regex), the
  parser (`hosts` and Adblock Plus syntaxes), and the updater (fetches sources on a timer,
  rebuilds the matcher atomically). Whitelist always wins over blocklist.
- **`internal/resolver`** — upstream forwarding over DNS-over-HTTPS with a small TTL cache.
- **`internal/metrics`** — SQLite (pure-Go `modernc.org/sqlite`) query log + aggregations.
- **`internal/api`** — `net/http` JSON API bound to `127.0.0.1:8353`, consumed by the app.
- **`internal/config`** — YAML config (listen addrs, upstreams, sources, block mode, etc.).

### `app/` — Tauri desktop app
Rust shell (`src-tauri`) + React/TypeScript frontend. The daemon is bundled as a Tauri
**sidecar** binary; the app manages its lifecycle and talks to it over the local HTTP API.
Views: dashboard (stats + time series), query log, blocklist sources, whitelist/blacklist
editor, pause/kill switch.

## Data flow

```
app  ──HTTP(127.0.0.1:8353)──►  core API  ──►  metrics store (SQLite)
                                    │
device apps ──DNS(127.0.0.1:53)──► core DNS ──► matcher ──► block  OR  DoH upstream
```

## HTTP API (v1)

| Method | Path                    | Purpose                                  |
|--------|-------------------------|------------------------------------------|
| GET    | `/api/status`           | daemon status, pause state, versions     |
| GET    | `/api/stats`            | totals, %blocked, time series            |
| GET    | `/api/queries`          | recent query log (paged)                 |
| GET    | `/api/toplists`         | top blocked domains / top clients        |
| GET    | `/api/blocklists`       | configured sources + last-update info    |
| POST   | `/api/blocklists/update`| force a blocklist refresh                |
| GET    | `/api/rules`            | whitelist + blacklist entries            |
| POST   | `/api/rules`            | add a whitelist/blacklist rule           |
| DELETE | `/api/rules/{id}`       | remove a rule                            |
| POST   | `/api/control/pause`    | pause blocking (optional duration)       |
| POST   | `/api/control/resume`   | resume blocking                          |

## Roadmap

- [ ] Core DNS sinkhole + metrics + API (scaffolded).
- [ ] DoH upstream + cache hardening.
- [ ] Blocklist updater with ETag/If-Modified-Since + on-disk cache.
- [ ] Tauri dashboard wired to the API.
- [ ] `launchd` install/uninstall flow from the app (with privilege prompt).
- [ ] Per-client / per-app attribution (map source port → process via `lsof`).
- [ ] Optional cosmetic-filtering browser extension companion.

### Cosmetic filtering (out of scope for core)
DNS can't hide the empty slot a blocked ad leaves, nor block first-party ads served from
the content domain. That requires DOM/CSS manipulation inside the page — a browser
extension. Kept out of the daemon deliberately; may ship later as a companion.
