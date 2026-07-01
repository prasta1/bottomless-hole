#!/usr/bin/env bash
# Restore macOS DNS to DHCP-provided servers (undo set-dns.sh). Needs sudo.
set -euo pipefail

networksetup -listallnetworkservices | tail -n +2 | while IFS= read -r service; do
  case "$service" in
    \**) continue ;;
  esac
  echo "Reverting DNS for '$service' -> DHCP"
  # "Empty" clears the manual list so the service falls back to DHCP.
  networksetup -setdnsservers "$service" "Empty"
done

dscacheutil -flushcache 2>/dev/null || true
killall -HUP mDNSResponder 2>/dev/null || true
echo "Done. macOS DNS restored to defaults."
