#!/usr/bin/env bash
# 起動中のスタック(Floci + envs/local の `terraform apply`)に対するエンドツーエンドのスモークテスト。
# upload -> complete -> metadata -> download -> バイト単位の比較と、上限のチェック。
# 使い方: scripts/smoke.sh [API_BASE_URL]   (既定は terraform output の api_base_url)
set -u

root=$(cd "$(dirname "$0")/.." && pwd)
api=${1:-$(terraform -chdir="$root/infra/terraform/envs/local" output -raw api_base_url 2>/dev/null)}
[ -n "$api" ] || { echo "API base URL not found (run terraform apply first, or pass it as an argument)" >&2; exit 2; }

fails=0
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; fails=$((fails + 1)); }
check() { # 説明 期待値 実測値
  if [ "$2" = "$3" ]; then pass "$1"; else fail "$1 (expected '$2', got '$3')"; fi
}

tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
head -c 4096 /dev/urandom > "$tmp/in.bin"
size=$(wc -c < "$tmp/in.bin")
echo "API: $api"

check "health" 200 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/health")"

echo "== upload =="
body=$(jq -n --argjson size "$size" '{filename:"テスト 請求書.bin", size:$size, contentType:"application/octet-stream", expiresIn:300, maxDownloads:2}')
res=$(curl -s -w '\n%{http_code}' -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d "$body")
check "POST /api/uploads" 201 "$(echo "$res" | tail -1)"
json=$(echo "$res" | sed '$d')
id=$(echo "$json" | jq -r .id)
token=$(echo "$json" | jq -r .manageToken)
put_url=$(echo "$json" | jq -r .upload.url)
echo "id=$id presign host: $(echo "$put_url" | sed -E 's#(https?://[^/]+).*#\1#')"

echo "== before the upload is completed =="
check "GET pending file -> 404" 404 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/$id")"
check "complete without upload -> 400" 400 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$id/complete" -H "Authorization: Bearer $token")"

echo "== PUT to S3 (presigned) =="
check "PUT" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X PUT "$put_url" --data-binary @"$tmp/in.bin")"
check "complete with wrong token -> 401" 401 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$id/complete" -H "Authorization: Bearer $id.wrong")"
res=$(curl -s -w '\n%{http_code}' -X POST "$api/api/uploads/$id/complete" -H "Authorization: Bearer $token")
check "complete" 200 "$(echo "$res" | tail -1)"
check "complete is idempotent" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$id/complete" -H "Authorization: Bearer $token")"

echo "== metadata =="
meta=$(curl -s "$api/api/files/$id")
check "filename" "テスト 請求書.bin" "$(echo "$meta" | jq -r .filename)"
check "size" "$size" "$(echo "$meta" | jq -r .size)"

echo "== download (maxDownloads = 2) =="
for n in 1 2; do
  res=$(curl -s -w '\n%{http_code}' -X POST "$api/api/files/$id/download")
  check "download #$n" 200 "$(echo "$res" | tail -1)"
  url=$(echo "$res" | sed '$d' | jq -r .url)
  curl -s -D "$tmp/h$n.txt" -o "$tmp/out$n.bin" "$url"
  cmp -s "$tmp/in.bin" "$tmp/out$n.bin" && pass "downloaded bytes #$n match" || fail "downloaded bytes #$n differ"
done
disp=$(grep -i '^content-disposition' "$tmp/h1.txt" | tr -d '\r')
echo "Content-Disposition: ${disp#*: }"
case "$disp" in *"UTF-8''%E3%83%86%E3%82%B9%E3%83%88"*) pass "Content-Disposition carries the Japanese filename" ;; *) fail "Content-Disposition missing the filename" ;; esac

res=$(curl -s -w '\n%{http_code}' -X POST "$api/api/files/$id/download")
check "3rd download -> 410" 410 "$(echo "$res" | tail -1)"
check "error code" exhausted "$(echo "$res" | sed '$d' | jq -r .error.code)"

echo "== size mismatch (Floci accepts any PUT size, so complete must reject) =="
body=$(jq -n '{filename:"bad.bin", size:5}')
json=$(curl -s -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d "$body")
id2=$(echo "$json" | jq -r .id); token2=$(echo "$json" | jq -r .manageToken); put2=$(echo "$json" | jq -r .upload.url)
curl -s -o /dev/null -X PUT "$put2" --data-binary 'helloworld'
check "complete with size mismatch -> 400" 400 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$id2/complete" -H "Authorization: Bearer $token2")"

echo "== validation =="
check "size over limit -> 413" 413 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d '{"filename":"a","size":104857601}')"
check "unknown file -> 404" 404 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/doesnotexist")"
check "request id header" 1 "$(curl -s -D - -o /dev/null "$api/api/health" | grep -ci '^x-request-id')"

echo
[ "$fails" -eq 0 ] && echo "ALL PASSED" || echo "$fails FAILED"
exit "$fails"
