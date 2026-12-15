# ローカル環境のセットアップ用イメージ。Lambda のビルドと Terraform の apply を、
# ホストに Go や Terraform を入れなくても実行できるようにする(compose.yaml の setup サービス)。
FROM hashicorp/terraform:1.17 AS terraform

FROM golang:1.27
# zip: Lambda のアーカイブ作成、awscli: envs/local の SES ID 作成(docs/floci-spike.md)、
# curl: Floci の起動待ち
RUN apt-get update \
 && apt-get install -y --no-install-recommends awscli ca-certificates curl jq zip \
 && rm -rf /var/lib/apt/lists/*
COPY --from=terraform /bin/terraform /usr/local/bin/terraform
