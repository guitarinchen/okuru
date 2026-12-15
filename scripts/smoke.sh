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

echo "== password protection, lockout, manage, delete, notify =="
pw="smoke-test-password"
body=$(jq -n --arg pw "$pw" --argjson size "$size" '{filename:"秘密.bin", size:$size, password:$pw, maxDownloads:3, notifyTarget:"smoke@example.com"}')
json=$(curl -s -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d "$body")
pid=$(echo "$json" | jq -r .id); ptoken=$(echo "$json" | jq -r .manageToken); pput=$(echo "$json" | jq -r .upload.url)
curl -s -o /dev/null -X PUT "$pput" --data-binary @"$tmp/in.bin"
check "complete (password file)" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$pid/complete" -H "Authorization: Bearer $ptoken")"

meta=$(curl -s "$api/api/files/$pid")
check "requiresPassword" true "$(echo "$meta" | jq -r .requiresPassword)"
check "filename is hidden before the password check" null "$(echo "$meta" | jq -r '.filename // "null"')"
check "size is hidden before the password check" null "$(echo "$meta" | jq -r '.size // "null"')"

BAD_PW_BODY='{"password":"wrong-value"}'  # betterleaks:allow
SHORT_PW_BODY='{"filename":"a","size":1,"password":"short"}'  # betterleaks:allow
dl() { curl -s -w '\n%{http_code}' -X POST "$api/api/files/$pid/download" -H 'Content-Type: application/json' -d "$1"; }
check "no password -> 403" 403 "$(dl '{}' | tail -1)"
check "wrong password -> 403" 403 "$(dl "$BAD_PW_BODY" | tail -1)"
res=$(dl "$(jq -n --arg pw "$pw" '{password:$pw}')")
check "correct password -> 200" 200 "$(echo "$res" | tail -1)"
check "filename revealed after the password check" "秘密.bin" "$(echo "$res" | sed '$d' | jq -r .filename)"
curl -s -o "$tmp/pout.bin" "$(echo "$res" | sed '$d' | jq -r .url)"
cmp -s "$tmp/in.bin" "$tmp/pout.bin" && pass "password file bytes match" || fail "password file bytes differ"

echo "-- lockout (5 failures lock for 15 minutes)"
for n in 1 2 3 4; do dl "$BAD_PW_BODY" >/dev/null; done
res=$(dl "$BAD_PW_BODY")
check "5th failure -> 423" 423 "$(echo "$res" | tail -1)"
check "retryAfter" 900 "$(echo "$res" | sed '$d' | jq -r .error.retryAfter)"
res=$(dl "$(jq -n --arg pw "$pw" '{password:$pw}')")
check "correct password while locked -> 423" 423 "$(echo "$res" | tail -1)"

echo "-- manage"
check "manage without token -> 401" 401 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/$pid/manage")"
check "manage with another file's token -> 401" 401 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/$pid/manage" -H "Authorization: Bearer $token")"
mg=$(curl -s "$api/api/files/$pid/manage" -H "Authorization: Bearer $ptoken")
check "manage downloadCount" 1 "$(echo "$mg" | jq -r .downloadCount)"
check "manage maxDownloads" 3 "$(echo "$mg" | jq -r .maxDownloads)"
types=$(echo "$mg" | jq -r '[.events[].type] | unique | join(",")')
check "history has created/completed/download_issued/password_failed" "completed,created,download_issued,password_failed" "$types"
check "history never exposes a raw IP" 0 "$(echo "$mg" | jq -r '[.events[].ipHash // "" | select(test("[.:]"))] | length')"

echo "-- delete"
check "DELETE without token -> 401" 401 "$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "$api/api/files/$pid")"
check "DELETE" 204 "$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "$api/api/files/$pid" -H "Authorization: Bearer $ptoken")"
check "DELETE is idempotent" 204 "$(curl -s -o /dev/null -w '%{http_code}' -X DELETE "$api/api/files/$pid" -H "Authorization: Bearer $ptoken")"
check "GET after delete -> 404" 404 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/$pid")"
bucket=$(terraform -chdir="$root/infra/terraform/envs/local" output -raw files_bucket 2>/dev/null)
if [ -n "$bucket" ] && command -v aws >/dev/null; then
  if AWS_ENDPOINT_URL="${AWS_ENDPOINT_URL:-http://localhost:4566}" AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=us-east-1 \
    aws s3api head-object --bucket "$bucket" --key "files/$pid" >/dev/null 2>&1; then
    fail "stored bytes still exist after DELETE"
  else
    pass "stored bytes are gone from S3"
  fi
fi
check "manage shows the tombstone" deleted "$(curl -s "$api/api/files/$pid/manage" -H "Authorization: Bearer $ptoken" | jq -r .status)"

echo "== validation =="
check "password too short -> 400" 400 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d "$SHORT_PW_BODY")"
check "invalid notifyTarget -> 400" 400 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d '{"filename":"a","size":1,"notifyTarget":"nope"}')"
check "size over limit -> 413" 413 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d '{"filename":"a","size":104857601}')"
check "unknown file -> 404" 404 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/doesnotexist")"
check "request id header" 1 "$(curl -s -D - -o /dev/null "$api/api/health" | grep -ci '^x-request-id')"

echo "== notification e-mail (api -> SNS -> mailer Lambda -> SES) =="
nbody=$(jq -n '{filename:"notify.bin", size:4096, expiresIn:300, notifyTarget:"sender@example.com"}')
njson=$(curl -s -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d "$nbody")
nid=$(echo "$njson" | jq -r .id); ntoken=$(echo "$njson" | jq -r .manageToken)
curl -s -o /dev/null -X PUT "$(echo "$njson" | jq -r .upload.url)" --data-binary @"$tmp/in.bin"
check "complete (notify)" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$nid/complete" -H "Authorization: Bearer $ntoken")"
check "download (notify)" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/files/$nid/download")"
if command -v aws >/dev/null; then
  export AWS_ENDPOINT_URL="${AWS_ENDPOINT_URL:-http://localhost:4566}" AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=us-east-1
  sent=""
  for _ in $(seq 1 20); do
    sent=$(aws logs filter-log-events --log-group-name /aws/lambda/okuru-local-mailer --filter-pattern "\"$nid\"" \
      --query 'events[].message' --output text 2>/dev/null | grep -c 'notification e-mail sent')
    [ "${sent:-0}" -ge 1 ] && break
    sleep 2
  done
  check "mailer sent the notification e-mail" 1 "$([ "${sent:-0}" -ge 1 ] && echo 1 || echo 0)"
fi

echo "== finalize (SHA-256 is recorded asynchronously via S3 -> SQS -> Lambda) =="
want=$(sha256sum "$tmp/in.bin" | cut -d' ' -f1)
got=""
for _ in $(seq 1 30); do
  got=$(curl -s "$api/api/files/$id/manage" -H "Authorization: Bearer $token" | jq -r '.sha256 // ""')
  [ -n "$got" ] && break
  sleep 2
done
check "sha256 recorded by finalize" "$want" "$got"

echo "== cleanup (expiry 60 s; set SKIP_CLEANUP=1 to skip the wait) =="
if [ -z "${SKIP_CLEANUP:-}" ]; then
  cbody=$(jq -n '{filename:"short-lived.bin", size:4096, expiresIn:60}')
  cjson=$(curl -s -X POST "$api/api/uploads" -H 'Content-Type: application/json' -d "$cbody")
  cid=$(echo "$cjson" | jq -r .id); ctoken=$(echo "$cjson" | jq -r .manageToken)
  curl -s -o /dev/null -X PUT "$(echo "$cjson" | jq -r .upload.url)" --data-binary @"$tmp/in.bin"
  check "complete (short-lived)" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$api/api/uploads/$cid/complete" -H "Authorization: Bearer $ctoken")"
  echo "waiting 65 s for the file to expire..."
  sleep 65
  check "expired file -> 410 before cleanup" 410 "$(curl -s -o /dev/null -w '%{http_code}' "$api/api/files/$cid")"
  export AWS_ENDPOINT_URL="${AWS_ENDPOINT_URL:-http://localhost:4566}" AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=us-east-1
  fn=$(terraform -chdir="$root/infra/terraform/envs/local" output -raw cleanup_function 2>/dev/null)
  if [ -n "$fn" ] && command -v aws >/dev/null; then
    aws lambda invoke --function-name "$fn" --payload '{}' --cli-binary-format raw-in-base64-out "$tmp/cleanup.out" >/dev/null 2>&1
    check "cleanup marked the file deleted" deleted "$(curl -s "$api/api/files/$cid/manage" -H "Authorization: Bearer $ctoken" | jq -r .status)"
    check "deleted reason" expired "$(curl -s "$api/api/files/$cid/manage" -H "Authorization: Bearer $ctoken" | jq -r .deletedReason)"
    if aws s3api head-object --bucket "$bucket" --key "files/$cid" >/dev/null 2>&1; then
      fail "cleanup left the object in S3"
    else
      pass "cleanup removed the object from S3"
    fi
  else
    fail "cleanup function or aws CLI not available"
  fi
fi

echo
[ "$fails" -eq 0 ] && echo "ALL PASSED" || echo "$fails FAILED"
exit "$fails"
