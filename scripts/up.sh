#!/usr/bin/env bash
# ローカルスタック全体を立ち上げる: Floci、Lambda の zip、Terraform のリソース。
# 使い方: scripts/up.sh      その後: scripts/dev.sh
# 必要なもの: docker(compose)、terraform、go、zip。
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
endpoint=${FLOCI_ENDPOINT:-http://localhost:4566}

docker compose -f "$root/compose.yaml" up -d floci

echo "waiting for Floci at $endpoint ..."
for _ in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "$endpoint/" || true)
  [ "$code" != "000" ] && break
  sleep 2
done
[ "$code" != "000" ] || { echo "Floci did not start; see: docker compose logs" >&2; exit 1; }

"$root/scripts/build-lambda.sh"

tf=(terraform -chdir="$root/infra/terraform/envs/local")
"${tf[@]}" init -input=false
"${tf[@]}" apply -input=false -auto-approve

echo
echo "Ready. API: $("${tf[@]}" output -raw api_base_url)"
echo "Next: scripts/dev.sh   (web UI on http://localhost:5173)   |   scripts/smoke.sh   (API check)"
