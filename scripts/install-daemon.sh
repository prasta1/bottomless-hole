#!/usr/bin/env bash
# Install the BottomlessHole daemon as a macOS LaunchDaemon so it runs at boot
# (as root, so it can bind DNS on port 53). Needs sudo.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PREFIX="/usr/local/bottomlesshole"
PLIST_SRC="$REPO_ROOT/deploy/com.bottomlesshole.daemon.plist"
PLIST_DST="/Library/LaunchDaemons/com.bottomlesshole.daemon.plist"
BINARY="$REPO_ROOT/bin/bottomlesshole"

if [[ ! -x "$BINARY" ]]; then
  echo "error: $BINARY not found. Build it first:" >&2
  echo "  (cd core && go build -o ../bin/bottomlesshole ./...)" >&2
  exit 1
fi

echo "Installing binary and config to $PREFIX"
mkdir -p "$PREFIX/data"
install -m 0755 "$BINARY" "$PREFIX/bottomlesshole"
if [[ ! -f "$PREFIX/config.yaml" ]]; then
  install -m 0644 "$REPO_ROOT/core/config.example.yaml" "$PREFIX/config.yaml"
fi

echo "Installing LaunchDaemon to $PLIST_DST"
install -m 0644 "$PLIST_SRC" "$PLIST_DST"

echo "Loading daemon"
launchctl unload "$PLIST_DST" 2>/dev/null || true
launchctl load -w "$PLIST_DST"

echo "Done. Next: sudo $REPO_ROOT/scripts/set-dns.sh"
