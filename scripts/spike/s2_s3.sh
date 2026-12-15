#!/usr/bin/env bash
# Spike S2/S3: DynamoDB conditional update and sparse GSI range query on Floci.
# Throwaway script. Usage: bash scripts/spike/s2_s3.sh
set -u

export AWS_ENDPOINT_URL=${AWS_ENDPOINT_URL:-http://localhost:4566}
export AWS_DEFAULT_REGION=us-east-1
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
export AWS_PAGER=""

T=spike-files
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; }

aws dynamodb delete-table --table-name "$T" >/dev/null 2>&1

aws dynamodb create-table --table-name "$T" \
  --attribute-definitions AttributeName=pk,AttributeType=S AttributeName=gsi1pk,AttributeType=S AttributeName=gsi1sk,AttributeType=N \
  --key-schema AttributeName=pk,KeyType=HASH \
  --billing-mode PAY_PER_REQUEST \
  --global-secondary-indexes 'IndexName=gsi1,KeySchema=[{AttributeName=gsi1pk,KeyType=HASH},{AttributeName=gsi1sk,KeyType=RANGE}],Projection={ProjectionType=ALL}' \
  >/dev/null || { fail "create-table"; exit 1; }

aws dynamodb put-item --table-name "$T" --item '{"pk":{"S":"a"},"download_count":{"N":"0"},"max_downloads":{"N":"1"},"gsi1pk":{"S":"SWEEP"},"gsi1sk":{"N":"100"}}'
aws dynamodb put-item --table-name "$T" --item '{"pk":{"S":"b"},"gsi1pk":{"S":"SWEEP"},"gsi1sk":{"N":"900"}}'
aws dynamodb put-item --table-name "$T" --item '{"pk":{"S":"c"}}'

consume() {
  aws dynamodb update-item --table-name "$T" --key '{"pk":{"S":"a"}}' \
    --update-expression 'SET download_count = download_count + :one' \
    --condition-expression 'download_count < max_downloads' \
    --expression-attribute-values '{":one":{"N":"1"}}' 2>&1
}

echo "== S2 =="
out=$(consume); rc=$?
[ $rc -eq 0 ] && pass "S2 1st update succeeded" || fail "S2 1st update: $out"
out=$(consume); rc=$?
if [ $rc -ne 0 ] && echo "$out" | grep -q ConditionalCheckFailedException; then
  pass "S2 2nd update -> ConditionalCheckFailedException"
else
  fail "S2 2nd update (rc=$rc): $out"
fi
aws dynamodb get-item --table-name "$T" --key '{"pk":{"S":"a"}}' --query 'Item.download_count.N' --output text

query() {
  aws dynamodb query --table-name "$T" --index-name gsi1 \
    --key-condition-expression 'gsi1pk = :p AND gsi1sk <= :t' \
    --expression-attribute-values '{":p":{"S":"SWEEP"},":t":{"N":"500"}}' \
    --query 'Items[].pk.S' --output json 2>&1
}

echo "== S3 =="
r=$(query | tr -d ' \n')
[ "$r" = '["a"]' ] && pass "S3 range query returns only a" || fail "S3 range query: $r"

aws dynamodb update-item --table-name "$T" --key '{"pk":{"S":"a"}}' --update-expression 'REMOVE gsi1pk'
r=$(query | tr -d ' \n')
[ "$r" = '[]' ] && pass "S3 item disappears after removing gsi1pk" || fail "S3 sparse index: $r"

echo "== done =="
