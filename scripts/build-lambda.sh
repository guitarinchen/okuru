#!/usr/bin/env bash
# Build the Lambdas (provided.al2023) into backend/build/{api,cleanup,finalize}.zip.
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

for name in api cleanup finalize; do
  mkdir -p "$out/$name"
  (cd "$root/backend" && GOOS=linux GOARCH=$goarch CGO_ENABLED=0 \
    go build -trimpath -tags lambda.norpc -ldflags="-s -w" -o "$out/$name/bootstrap" "./cmd/$name")
  rm -f "$out/$name.zip"
  (cd "$out/$name" && zip -q "../$name.zip" bootstrap)
  echo "built $out/$name.zip ($arch)"
done
