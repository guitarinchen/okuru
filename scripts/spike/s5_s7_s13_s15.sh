#!/usr/bin/env bash
# Spike S5/S6/S7 (curl-level), S13 (TTL), S14 (lifecycle), S15 (SSM) on Floci.
# Browser-level checks for S4-S7 are still needed separately.
# Throwaway script. Usage: bash scripts/spike/s5_s7_s13_s15.sh
set -u

export AWS_ENDPOINT_URL=${AWS_ENDPOINT_URL:-http://localhost:4566}
export AWS_DEFAULT_REGION=us-east-1
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
export AWS_PAGER=""

B=spike-bucket
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; }
info() { echo "INFO: $*"; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "== S5/S6: presigned GET with ResponseContentDisposition =="
aws s3 mb "s3://$B" >/dev/null 2>&1
echo "hello okuru" > "$tmp/in.txt"
aws s3api put-object --bucket "$B" --key files/test1 --body "$tmp/in.txt" >/dev/null || fail "put-object"

# RFC 5987 encoded name for "テスト.txt"
disp="attachment; filename*=UTF-8''%E3%83%86%E3%82%B9%E3%83%88.txt"
url=$(aws s3 presign "s3://$B/files/test1" --expires-in 300)
info "presign url host: $(echo "$url" | sed -E 's#(https?://[^/]+).*#\1#')"

# aws s3 presign has no response-* option; add via query and re-sign with boto-free approach:
# use s3api get-object to verify behaviour of plain URL, then test the response override param.
code=$(curl -s -o "$tmp/out.txt" -w '%{http_code}' "$url")
[ "$code" = 200 ] && [ "$(cat "$tmp/out.txt")" = "hello okuru" ] && pass "S6 plain presigned GET via curl" || fail "S6 presigned GET code=$code"

enc=$(printf %s "$disp" | jq -sRr @uri)
code=$(curl -s -D "$tmp/h.txt" -o /dev/null -w '%{http_code}' "${url}&response-content-disposition=${enc}")
info "response-content-disposition appended unsigned -> HTTP $code (real AWS returns 403; Go SDK presign signs it)"
grep -i '^content-disposition' "$tmp/h.txt" || info "no Content-Disposition header returned"
info "S5 proper check: sign with ResponseContentDisposition in Go SDK (next spike step)"

echo "== S7: CORS =="
cat > "$tmp/cors.json" <<'EOF'
{"CORSRules":[{"AllowedOrigins":["http://localhost:5173"],"AllowedMethods":["GET","PUT","HEAD"],"AllowedHeaders":["*"],"ExposeHeaders":["ETag"],"MaxAgeSeconds":3000}]}
EOF
aws s3api put-bucket-cors --bucket "$B" --cors-configuration "file://$tmp/cors.json" && pass "S7 put-bucket-cors accepted" || fail "S7 put-bucket-cors"
aws s3api get-bucket-cors --bucket "$B" --query 'CORSRules[0].ExposeHeaders' --output json
code=$(curl -s -D "$tmp/c.txt" -o /dev/null -w '%{http_code}' -X OPTIONS "$url" \
  -H 'Origin: http://localhost:5173' -H 'Access-Control-Request-Method: PUT' -H 'Access-Control-Request-Headers: content-type')
info "preflight HTTP $code"
grep -i '^access-control' "$tmp/c.txt" || fail "S7 no Access-Control-* headers in preflight"
curl -s -D "$tmp/g.txt" -o /dev/null -H 'Origin: http://localhost:5173' "$url"
grep -i '^access-control-\(allow-origin\|expose-headers\)' "$tmp/g.txt" && pass "S7 CORS headers on GET" || fail "S7 no CORS headers on GET"

echo "== S13: DynamoDB TTL =="
T=spike-ttl
aws dynamodb delete-table --table-name "$T" >/dev/null 2>&1
aws dynamodb create-table --table-name "$T" --attribute-definitions AttributeName=pk,AttributeType=S \
  --key-schema AttributeName=pk,KeyType=HASH --billing-mode PAY_PER_REQUEST >/dev/null
aws dynamodb update-time-to-live --table-name "$T" --time-to-live-specification Enabled=true,AttributeName=ttl >/dev/null \
  && pass "S13 update-time-to-live accepted" || fail "S13 update-time-to-live"
aws dynamodb describe-time-to-live --table-name "$T" --query 'TimeToLiveDescription' --output json
past=$(( $(date +%s) - 3600 ))
aws dynamodb put-item --table-name "$T" --item "{\"pk\":{\"S\":\"expired\"},\"ttl\":{\"N\":\"$past\"}}"
info "item with past ttl written; re-check later: aws dynamodb get-item --table-name $T --key '{\"pk\":{\"S\":\"expired\"}}'"

echo "== S14: S3 lifecycle =="
cat > "$tmp/lc.json" <<'EOF'
{"Rules":[{"ID":"expire-files","Status":"Enabled","Filter":{"Prefix":"files/"},"Expiration":{"Days":8},"AbortIncompleteMultipartUpload":{"DaysAfterInitiation":1}}]}
EOF
aws s3api put-bucket-lifecycle-configuration --bucket "$B" --lifecycle-configuration "file://$tmp/lc.json" \
  && pass "S14 put-bucket-lifecycle-configuration accepted" || fail "S14 lifecycle"
aws s3api get-bucket-lifecycle-configuration --bucket "$B" --query 'Rules[].ID' --output json

echo "== S15: SSM =="
aws ssm put-parameter --name /okuru/spike/salt --type SecureString --value s3cret --overwrite >/dev/null \
  && pass "S15 put-parameter" || fail "S15 put-parameter"
v=$(aws ssm get-parameter --name /okuru/spike/salt --with-decryption --query Parameter.Value --output text 2>&1)
[ "$v" = s3cret ] && pass "S15 get-parameter" || fail "S15 get-parameter: $v"

echo "== done =="
