# BottomlessHole 🕳️

A local, **undetectable ad sinkhole for macOS** — think Pi-hole, but running entirely
on your own MacBook and protecting *every* app (Safari, Chrome, Firefox, Electron apps,
native app telemetry — the whole OS), not just one browser.

Ads and trackers are blocked at the **DNS layer**, so the ad host never even resolves
to an IP. Nothing is injected into web pages, so there's no extension fingerprint for
anti-adblock scripts to detect — blocked hosts simply look like ordinary network
failures.

## How it works

```
 macOS system DNS ──► 127.0.0.1  (set via networksetup)
                         │
                         ▼
   ┌─────────────────────────────────────────────┐
   │  BottomlessHole daemon  (Go, runs via launchd)│
   │   • DNS server on 127.0.0.1                    │
   │   • blocked domain  → NXDOMAIN / 0.0.0.0       │
   │   • allowed domain  → forwarded upstream (DoH) │
   │   • SQLite query log + metrics                 │
   │   • local HTTP API on 127.0.0.1:8353           │
   │   • blocklist auto-updater (timer)             │
   └─────────────────────────┬─────────────────────┘
                             ▼
   ┌─────────────────────────────────────────────┐
   │  BottomlessHole.app  (Tauri desktop UI)        │
   │   dashboard · metrics · whitelist · pause      │
   └─────────────────────────────────────────────┘
```

- **Blocklists** are pulled from live community repos (StevenBlack/hosts, OISD, Hagezi,
  AdGuard, EasyList) and refreshed on a timer. Both `hosts` and Adblock Plus filter
  syntaxes are parsed.
- **Whitelisting / blacklisting** with exact, wildcard, and regex rules that survive
  blocklist updates.
- **Encrypted upstream** — clean queries are forwarded over DNS-over-HTTPS, so your
  browsing lookups aren't visible to the local network / ISP.
- **Metrics** — total queries, % blocked, top blocked domains, top clients, and a live
  query log.
- **Pause / kill switch** from the desktop app.

## Repo layout

| Path        | What                                                              |
|-------------|-------------------------------------------------------------------|
| `core/`     | Go daemon — DNS sinkhole, blocklist engine, metrics, HTTP API     |
| `app/`      | Tauri desktop app (Rust shell + React/TS frontend)                |
| `scripts/`  | Helper scripts to point macOS DNS at the daemon and back          |
| `deploy/`   | `launchd` plist to run the daemon at boot                         |
| `ARCHITECTURE.md` | Design rationale and component detail                       |

## Quick start (development)

```bash
# 1. Build & run the core daemon
cd core
go build -o ../bin/bottomlesshole ./...
sudo ../bin/bottomlesshole --config config.example.yaml     # binds DNS on :53

# 2. Point macOS at it (run once; revert with scripts/unset-dns.sh)
sudo ../scripts/set-dns.sh

# 3. Run the desktop app
cd ../app
npm install
npm run tauri dev
```

> **Note on "undetectable":** DNS sinkholing is far stealthier than a browser extension,
> but nothing is 100%. A site can still *infer* blocking from a failed request and show
> an anti-adblock nag. Defeating those specifically needs a cosmetic-filtering browser
> extension layer, which is intentionally out of scope for the core daemon (see
> `ARCHITECTURE.md` → "Cosmetic filtering").

## Status

Early scaffold. The Go core compiles and runs a working DNS sinkhole with metrics and an
HTTP API; the Tauri app provides the dashboard shell. See `ARCHITECTURE.md` for the
roadmap and the `TODO`s throughout the code.
