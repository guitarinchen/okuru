#!/usr/bin/env bash
# Spike S16: do resources survive a Floci container restart? (throwaway)
# Run from the repo root: bash scripts/spike/s16_persist.sh
# Writes a marker item/object/parameter, restarts the floci container, and checks them again.
# Also re-checks S13 (did the expired TTL item in spike-ttl disappear by now?).
set -u

export AWS_ENDPOINT_URL=${AWS_ENDPOINT_URL:-http://localhost:4566}
export AWS_DEFAULT_REGION=us-east-1
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
export AWS_PAGER=""

pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; }
info() { echo "INFO: $*"; }

root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT

echo "== S13 re-check: expired item in spike-ttl =="
aws dynamodb get-item --table-name spike-ttl --key '{"pk":{"S":"expired"}}' --output json 2>&1 | head -5
info "empty output / no Item = deleted by TTL; an Item = still present"

echo "== S16: write markers =="
aws dynamodb put-item --table-name spike-files --item '{"pk":{"S":"persist-marker"}}' >/dev/null 2>&1 \
  || { aws dynamodb create-table --table-name spike-files --attribute-definitions AttributeName=pk,AttributeType=S \
        --key-schema AttributeName=pk,KeyType=HASH --billing-mode PAY_PER_REQUEST >/dev/null 2>&1
       aws dynamodb put-item --table-name spike-files --item '{"pk":{"S":"persist-marker"}}'; }
echo persisted > "$tmp/p.txt"
aws s3api put-object --bucket spike-bucket --key persist-marker --body "$tmp/p.txt" >/dev/null
aws ssm put-parameter --name /okuru/spike/persist --type String --value yes --overwrite >/dev/null
pass "markers written"

echo "== restarting floci (docker compose restart floci) =="
(cd "$root" && docker compose restart floci) 2>&1 | tail -3
for i in $(seq 1 30); do
  curl -s -o /dev/null "$AWS_ENDPOINT_URL/_floci/health" && break
  sleep 2
done

echo "== S16: verify after restart =="
aws dynamodb get-item --table-name spike-files --key '{"pk":{"S":"persist-marker"}}' --query 'Item.pk.S' --output text 2>&1 | grep -q persist-marker \
  && pass "S16 DynamoDB item survived" || fail "S16 DynamoDB item lost"
aws s3api head-object --bucket spike-bucket --key persist-marker >/dev/null 2>&1 \
  && pass "S16 S3 object survived" || fail "S16 S3 object lost"
[ "$(aws ssm get-parameter --name /okuru/spike/persist --query Parameter.Value --output text 2>&1)" = yes ] \
  && pass "S16 SSM parameter survived" || fail "S16 SSM parameter lost"
aws s3api get-bucket-cors --bucket spike-bucket >/dev/null 2>&1 \
  && pass "S16 bucket CORS config survived" || fail "S16 bucket CORS config lost"

echo "== done =="
