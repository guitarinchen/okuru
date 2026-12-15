#!/usr/bin/env bash
# SPA をビルドして AWS 環境に公開する(S3 + CloudFront の無効化)。
# 使い方: scripts/deploy-web.sh        (infra/terraform/envs/aws の output を使う)
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
tf=(terraform -chdir="$root/infra/terraform/envs/aws")
bucket=$("${tf[@]}" output -raw web_bucket)
dist=$("${tf[@]}" output -raw distribution_id)

npm --prefix "$root/web" ci
npm --prefix "$root/web" run build

# ハッシュ付きアセットは不変。index.html は常に再検証させる。
aws s3 sync "$root/web/dist" "s3://$bucket" --delete --exclude index.html \
  --cache-control 'public,max-age=31536000,immutable'
aws s3 cp "$root/web/dist/index.html" "s3://$bucket/index.html" \
  --cache-control 'no-cache' --content-type 'text/html; charset=utf-8'

aws cloudfront create-invalidation --distribution-id "$dist" --paths '/index.html' >/dev/null
echo "deployed to $("${tf[@]}" output -raw url)"
