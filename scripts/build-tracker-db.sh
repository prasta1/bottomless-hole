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
