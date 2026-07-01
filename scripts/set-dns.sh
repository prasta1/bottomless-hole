#!/usr/bin/env bash
# Point every active macOS network service at the local BottomlessHole sinkhole.
# Run once (needs sudo). Revert with unset-dns.sh.
set -euo pipefail

SINKHOLE_IP="${1:-127.0.0.1}"

# Iterate over all network services (Wi-Fi, Ethernet, etc.), skipping disabled ones.
networksetup -listallnetworkservices | tail -n +2 | while IFS= read -r service; do
  case "$service" in
    \**) continue ;; # a leading '*' marks a disabled service
  esac
  echo "Setting DNS for '$service' -> $SINKHOLE_IP"
  networksetup -setdnsservers "$service" "$SINKHOLE_IP"
done

# Flush the resolver cache so old answers don't linger.
dscacheutil -flushcache 2>/dev/null || true
killall -HUP mDNSResponder 2>/dev/null || true
echo "Done. macOS is now resolving through BottomlessHole."
