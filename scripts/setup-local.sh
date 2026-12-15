#!/usr/bin/env bash
# compose.yaml の setup サービスの中で実行される。Floci の起動を待ち、Lambda をビルドして
# Terraform を適用し、web コンテナが使う API の転送設定を書き出す。
# ホストで直接実行するのは scripts/up.sh。こちらはコンテナ内の固定パスを前提にする。
set -euo pipefail

root=/work
endpoint=${FLOCI_ENDPOINT:-http://floci:4566}
state=/data/terraform/local.tfstate

echo "waiting for Floci at $endpoint ..."
code=000
for _ in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "$endpoint/" || true)
  [ "$code" != "000" ] && break
  sleep 2
done
[ "$code" != "000" ] || { echo "Floci did not start" >&2; exit 1; }

mkdir -p /data/terraform /data/build
OUT_DIR=/data/build "$root/scripts/build-lambda.sh"

# Terraform の状態が無いのに Floci にリソースが残っていると、apply は「すでに存在する」で失敗する
# (setup が途中で中断された場合など)。原因が分かるように、先に検出して案内する。
if [ ! -s "$state" ] && aws dynamodb list-tables --endpoint-url "$endpoint" --output text 2>/dev/null | grep -q okuru-local; then
  echo "Floci already has okuru resources but the Terraform state is missing (an earlier setup was probably interrupted)." >&2
  echo "Reset everything and try again: docker compose down -v && docker compose up --build" >&2
  exit 1
fi

# 作業ツリーは読み取り専用でマウントされているため、Terraform の作業ディレクトリと状態は /data に置く
export TF_DATA_DIR=/data/terraform/dot
tf=(terraform -chdir="$root/infra/terraform/envs/local")
"${tf[@]}" init -input=false
"${tf[@]}" apply -input=false -auto-approve -state="$state" \
  -var "endpoint=$endpoint" \
  -var "lambda_zip=/data/build/api.zip" \
  -var "cleanup_zip=/data/build/cleanup.zip" \
  -var "finalize_zip=/data/build/finalize.zip" \
  -var "mailer_zip=/data/build/mailer.zip"

# web コンテナ(Caddy)が /api を API Gateway へ転送するための設定。
# API の ID は apply するまで分からないので、共有ボリューム経由で渡す。
api_id=$("${tf[@]}" output -state="$state" -raw api_id)
cat > /shared/api.caddy <<CADDY
rewrite * /restapis/${api_id}/\$default/_user_request_{uri}
reverse_proxy floci:4566 {
	header_up Host {upstream_hostport}
}
CADDY

echo
echo "Ready: http://localhost:5173"
