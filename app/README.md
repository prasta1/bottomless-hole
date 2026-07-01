# BottomlessHole desktop app

Tauri v2 shell (Rust) + React/TypeScript frontend. The UI talks to the Go daemon
over its local HTTP API at `http://127.0.0.1:8353`.

## Develop

```bash
npm install

# In one terminal, run the daemon yourself (it needs port 53):
(cd ../core && go build -o ../bin/bottomlesshole ./...)
sudo ../bin/bottomlesshole --config ../core/config.example.yaml

# In another, run the app (dev mode does NOT auto-spawn the daemon):
npm run tauri dev
```

## Package (macOS)

The daemon is bundled as a Tauri **sidecar**. Tauri expects the binary to be named
with the Rust target triple. Build and stage it before `tauri build`:

```bash
# Apple Silicon example:
(cd ../core && go build -o ../app/src-tauri/binaries/bottomlesshole-aarch64-apple-darwin ./...)
# Intel:
(cd ../core && GOARCH=amd64 go build -o ../app/src-tauri/binaries/bottomlesshole-x86_64-apple-darwin ./...)

npm run tauri build
```

In a packaged (release) build the app auto-spawns the bundled daemon on startup
(see `src-tauri/src/main.rs`). The daemon still needs elevated privileges to bind
port 53 — install it as a `LaunchDaemon` via `../scripts/install-daemon.sh` for the
robust setup, or lower `dns.listen` to a high port for a non-root dev configuration.

## Icons

`src-tauri/icons/icon.icns` is referenced by `tauri.conf.json` but not committed.
Generate a set from a PNG with `npm run tauri icon path/to/logo.png`.
