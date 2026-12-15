#!/usr/bin/env bash
# Spike S4: reproduce the browser PUT with curl, including the Origin header (throwaway).
# Requires scripts/spike/browser to be running (go run .) on localhost:5173.
# Usage: bash scripts/spike/put_check.sh
set -u

tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
printf 'hello' > "$tmp/body.txt"   # 5 bytes
size=5

presign() { curl -sS "http://localhost:5173/presign?kind=put&key=$1&size=$2&name=x.txt" | jq -r .url; }

echo "=== 1. correct size (5 bytes signed, 5 bytes sent), with Origin ==="
url=$(presign "files/curl-ok-$$" $size)
echo "url host: $(echo "$url" | sed -E 's#(https?://[^/]+).*#\1#')"
curl -sS -o "$tmp/resp1.txt" -D - -X PUT "$url" -H "Origin: http://localhost:5173" -H "Content-Type: text/plain" --data-binary @"$tmp/body.txt"
echo; echo "--- body:"; cat "$tmp/resp1.txt"; echo

echo "=== 2. size mismatch (5 signed, 10 sent), with Origin ==="
url=$(presign "files/curl-bad-$$" $size)
printf 'helloworld' > "$tmp/body2.txt"
curl -sS -o "$tmp/resp2.txt" -D - -X PUT "$url" -H "Origin: http://localhost:5173" -H "Content-Type: text/plain" --data-binary @"$tmp/body2.txt"
echo; echo "--- body:"; cat "$tmp/resp2.txt"; echo
