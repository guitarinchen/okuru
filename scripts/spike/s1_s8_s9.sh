#!/usr/bin/env bash
# Spike S1/S8/S9: build Go Lambda, terraform apply to Floci, invoke directly and via HTTP API, destroy.
# Throwaway script. Usage: bash scripts/spike/s1_s8_s9.sh [--keep]
#   --keep : skip terraform destroy at the end
#   LAMBDA_ENDPOINT=http://... overrides the endpoint the Lambda container uses to reach Floci.
set -u

here=$(cd "$(dirname "$0")" && pwd)
export AWS_ENDPOINT_URL=${AWS_ENDPOINT_URL:-http://localhost:4566}
export AWS_DEFAULT_REGION=us-east-1
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
export AWS_PAGER=""
LAMBDA_ENDPOINT=${LAMBDA_ENDPOINT:-http://host.docker.internal:4566}

pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*"; }
info() { echo "INFO: $*"; }

echo "== build =="
mkdir -p "$here/build"
(
  cd "$here/lambda" || exit 1
  [ -f go.mod ] || go mod init spike-lambda >/dev/null 2>&1
  go mod tidy 2>&1 | tail -5
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags lambda.norpc -o "$here/build/bootstrap" . || exit 1
) || { fail "go build"; exit 1; }
(cd "$here/build" && rm -f function.zip && zip -q function.zip bootstrap) || { fail "zip (is zip installed?)"; exit 1; }
pass "built build/function.zip"

echo "== S1: terraform apply =="
cd "$here/tf" || exit 1
terraform init -input=false >/dev/null 2>&1 || { terraform init -input=false; fail "S1 terraform init"; exit 1; }
if terraform apply -auto-approve -input=false -var "lambda_endpoint=$LAMBDA_ENDPOINT" 2>&1 | tail -25; then :; fi
api_id=$(terraform output -raw api_id 2>/dev/null)
fn=$(terraform output -raw function_name 2>/dev/null)
if [ -z "$api_id" ] || [ -z "$fn" ]; then
  fail "S1 terraform apply did not produce outputs (see log above)"
  exit 1
fi
pass "S1 terraform apply (api_id=$api_id)"

echo "== S8: lambda invoke =="
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
payload='{"version":"2.0","rawPath":"/api/spike","requestContext":{"http":{"method":"GET","path":"/api/spike"}}}'
aws lambda invoke --function-name "$fn" --cli-binary-format raw-in-base64-out --payload "$payload" "$tmp/out.json" \
  --query '[StatusCode,FunctionError]' --output text
if [ -s "$tmp/out.json" ]; then
  body=$(jq -r '.body // empty' "$tmp/out.json" 2>/dev/null)
  if [ -n "$body" ]; then
    echo "$body" | jq .
    echo "$body" | jq -e '.env.SPIKE_MARKER == "env-passed"' >/dev/null && pass "S8 env var passed" || fail "S8 env var not passed"
    echo "$body" | jq -e '.dynamodb_put == "ok"' >/dev/null && pass "S8 Lambda -> DynamoDB" || fail "S8 Lambda -> DynamoDB"
    echo "$body" | jq -e '.s3_put == "ok"' >/dev/null && pass "S8 Lambda -> S3" || fail "S8 Lambda -> S3"
    # S6: URL generated inside the Lambda, fetched from the host
    purl=$(echo "$body" | jq -r '.presign_get // empty')
    if [ -n "$purl" ]; then
      info "S6 presign host from Lambda: $(echo "$purl" | sed -E 's#(https?://[^/]+).*#\1#')"
      curl -s -D "$tmp/h.txt" -o "$tmp/dl.txt" -w 'S5/S6 GET (URL as generated): HTTP %{http_code}\n' "$purl"
      grep -i '^content-disposition' "$tmp/h.txt" || info "no Content-Disposition"
      # If the host is the Lambda-side one, retry with localhost
      lp=$(echo "$purl" | sed -E "s#^https?://[^/]+#http://localhost:4566#")
      curl -s -D "$tmp/h2.txt" -o /dev/null -w 'S5/S6 GET (host rewritten to localhost:4566): HTTP %{http_code}\n' "$lp"
    fi
  else
    cat "$tmp/out.json"; echo
    fail "S8 no body (function error?)"
  fi
else
  fail "S8 empty invoke output"
fi

echo "== S9: HTTP API =="
cands=(
  "http://localhost:4566/restapis/$api_id/\$default/_user_request_/api/health"
  "http://localhost:4566/restapis/$api_id/_user_request_/api/health"
  "http://$api_id.execute-api.localhost:4566/api/health"
  "http://localhost:4566/_aws/execute-api/$api_id/\$default/api/health"
  "http://localhost:4566/$api_id/api/health"
)
ok=""
for u in "${cands[@]}"; do
  code=$(curl -s -o "$tmp/api.txt" -w '%{http_code}' --max-time 20 "$u")
  info "$code  $u"
  if [ "$code" = 200 ]; then ok="$u"; cat "$tmp/api.txt"; echo; break; fi
done
[ -n "$ok" ] && pass "S9 /api/health = 200 via $ok" || fail "S9 no candidate URL returned 200 (check Floci docs for the invoke URL format)"

echo "== floci logs (tail) =="
docker logs --tail 30 okuru-floci-1 2>&1 | tail -30

if [ "${1:-}" != "--keep" ]; then
  echo "== S1: terraform destroy =="
  terraform destroy -auto-approve -input=false -var "lambda_endpoint=$LAMBDA_ENDPOINT" 2>&1 | tail -5 \
    && info "destroy finished (check 'Destroy complete' above)"
fi
echo "== done =="
