#!/usr/bin/env bash
# Download the free DB-IP "IP to Country Lite" database (MMDB format) used to
# geolocate blocked domains in the dashboard. Data © DB-IP (CC-BY-4.0). The DB
# is a monthly-refreshed data blob, so it lives under core/data/geoip/ and is
# gitignored — run this to fetch/refresh it. Geolocation degrades gracefully if
# the file is absent, so this step is optional.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEST_DIR="$ROOT/core/data/geoip"
DEST="$DEST_DIR/dbip-country-lite.mmdb"
mkdir -p "$DEST_DIR"

# DB-IP publishes a fresh file each month; try this month, then fall back to last.
try_month() {
  local ym="$1"
  local url="https://download.db-ip.com/free/dbip-country-lite-${ym}.mmdb.gz"
  echo "trying $url"
  curl -fsSL "$url" -o "$DEST.gz" 2>/dev/null
}

this_month="$(date +%Y-%m)"
last_month="$(date -v-1m +%Y-%m 2>/dev/null || date -d 'last month' +%Y-%m)"

if try_month "$this_month" || try_month "$last_month"; then
  gunzip -f "$DEST.gz"
  echo "geoip DB ready: $DEST ($(du -h "$DEST" | cut -f1))"
else
  echo "error: could not download the DB-IP country database" >&2
  exit 1
fi
