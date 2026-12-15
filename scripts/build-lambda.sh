#!/usr/bin/env bash
# Build the `api` Lambda (provided.al2023) into backend/build/api.zip.
# Usage: scripts/build-lambda.sh [x86_64|arm64]   (default x86_64, must match the Terraform `architecture` variable)
set -euo pipefail

arch=${1:-x86_64}
case "$arch" in
  x86_64) goarch=amd64 ;;
  arm64) goarch=arm64 ;;
  *) echo "unsupported architecture: $arch" >&2; exit 1 ;;
esac

root=$(cd "$(dirname "$0")/.." && pwd)
out="$root/backend/build"
mkdir -p "$out/api"

(cd "$root/backend" && GOOS=linux GOARCH=$goarch CGO_ENABLED=0 \
  go build -trimpath -tags lambda.norpc -ldflags="-s -w" -o "$out/api/bootstrap" ./cmd/api)

rm -f "$out/api.zip"
(cd "$out/api" && zip -q ../api.zip bootstrap)
echo "built $out/api.zip ($arch)"
