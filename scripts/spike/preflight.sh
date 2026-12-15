#!/usr/bin/env bash
# Spike: CORS preflight / reachability check for the browser S4-S7 failure (throwaway).
# Usage: bash scripts/spike/preflight.sh
set -u

for host in localhost.floci.io localhost; do
  url="http://$host:4566/spike-bucket/files/x"
  echo "=== OPTIONS (preflight, PUT) $url ==="
  curl -sS -o /dev/null -D - -X OPTIONS "$url" \
    -H "Origin: http://localhost:5173" \
    -H "Access-Control-Request-Method: PUT" \
    -H "Access-Control-Request-Headers: content-type"
  echo "curl exit: $?"
done

echo "=== resolution ==="
getent ahosts localhost.floci.io
echo "=== IPv4 only / IPv6 only ==="
curl -4 -sS -o /dev/null -w 'ipv4 localhost.floci.io: HTTP %{http_code}\n' "http://localhost.floci.io:4566/_floci/health" 2>&1
curl -6 -sS -o /dev/null -w 'ipv6 localhost.floci.io: HTTP %{http_code}\n' "http://localhost.floci.io:4566/_floci/health" 2>&1
