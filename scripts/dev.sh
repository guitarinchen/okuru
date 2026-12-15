#!/usr/bin/env bash
# ローカルスタック(Floci + envs/local の terraform apply)に対して Vite 開発サーバーを起動する。
# /api の中継先は、Terraform から取得した Floci の invoke URL。
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
api=$(terraform -chdir="$root/infra/terraform/envs/local" output -raw api_base_url)
echo "API_TARGET=$api"
cd "$root/web"
[ -d node_modules ] || npm install
API_TARGET="$api" exec npm run dev
