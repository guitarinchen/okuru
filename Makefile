# よく使うコマンドの入口。`make help` で一覧を表示する。
# ローカル環境の起動は Docker だけで済む。テストや lint はホストの Go / Node.js / Terraform を使う。

.DEFAULT_GOAL := help

# 統合テストの接続先。Floci と envs/local の既定の名前に合わせてある
INTEGRATION_ENV = AWS_ENDPOINT_URL=http://localhost:4566 AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test \
	AWS_REGION=us-east-1 APP_FILES_TABLE=okuru-local-files APP_EVENTS_TABLE=okuru-local-events \
	APP_FILES_BUCKET=okuru-local-files

# スモークテストの接続先。Docker で起動した場合の web サービス(/api を API Gateway へ転送する)
API_URL ?= http://localhost:5173

.PHONY: help
help: ## コマンド一覧を表示する
	@grep -E '^[a-zA-Z0-9_-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

##@ ローカル環境(Docker のみ)

.PHONY: up
up: ## Floci、Lambda のビルド、terraform apply、Web を起動する(http://localhost:5173)
	docker compose up -d --build
	docker compose logs setup | grep -E 'Ready|Error' || true

.PHONY: down
down: ## 停止する(状態は残る)
	docker compose down

.PHONY: reset
reset: ## 停止して、状態(ボリューム)もすべて消す
	docker compose down -v

.PHONY: logs
logs: ## ログを追う
	docker compose logs -f

##@ テスト

.PHONY: test
test: ## Go のユニットテスト
	cd backend && go test -race ./...

.PHONY: test-integration
test-integration: ## Go の統合テスト(make up のあと。Floci が必要)
	cd backend && $(INTEGRATION_ENV) go test -tags integration -count=1 -race ./internal/store/...

.PHONY: smoke
smoke: ## API の通し確認(make up のあと。約 2 分。SKIP_CLEANUP=1 で期限切れの待ちを省略)
	scripts/smoke.sh $(API_URL)

.PHONY: e2e
e2e: ## ブラウザ E2E(Playwright。make up のあと。初回は make e2e-install)
	cd web && npm run e2e

.PHONY: e2e-install
e2e-install: ## Playwright のブラウザ(Chromium)を入れる
	cd web && npm ci && npx playwright install chromium

##@ 静的検査

.PHONY: lint
lint: ## go vet、gofmt、svelte-check、ESLint、Prettier、terraform fmt
	cd backend && go vet ./... && test -z "$$(gofmt -l .)"
	cd web && npm run check && npm run lint && npx prettier --check .
	terraform fmt -check -recursive infra/terraform

.PHONY: build
build: ## Lambda の zip と SPA をビルドする
	scripts/build-lambda.sh
	cd web && npm run build

.PHONY: check
check: lint test build ## CI のうち、ローカルの環境なしで動く部分(lint、ユニットテスト、ビルド)をまとめて実行する

##@ 実 AWS へのデプロイ(infra/terraform/envs/aws。AWS の認証情報と Terraform が必要)
#
# 例: make deploy DOMAIN_NAME=files.example.com HOSTED_ZONE_ID=Z123...
# 値は terraform.tfvars に書いてもよい(その場合は指定を省略できる)。

# Lambda のアーキテクチャ。Terraform の architecture 変数と一致させる(x86_64 または arm64)
ARCH ?= x86_64

AWS_TF = terraform -chdir=infra/terraform/envs/aws
AWS_VARS = -var architecture=$(ARCH) \
	$(if $(DOMAIN_NAME),-var domain_name=$(DOMAIN_NAME)) \
	$(if $(HOSTED_ZONE_ID),-var hosted_zone_id=$(HOSTED_ZONE_ID)) \
	$(if $(MAIL_FROM),-var mail_from=$(MAIL_FROM)) \
	$(if $(AWS_REGION_NAME),-var region=$(AWS_REGION_NAME))

.PHONY: aws-init
aws-init: ## terraform init(実 AWS 用)
	$(AWS_TF) init

.PHONY: aws-plan
aws-plan: aws-init ## 変更内容を確認する(Lambda をビルドしてから plan)
	scripts/build-lambda.sh $(ARCH)
	$(AWS_TF) plan $(AWS_VARS)

.PHONY: aws-apply
aws-apply: aws-init ## インフラを作成・更新する(確認あり。証明書の検証と CloudFront の作成に十数分かかる)
	scripts/build-lambda.sh $(ARCH)
	$(AWS_TF) apply $(AWS_VARS)

.PHONY: aws-web
aws-web: ## SPA をビルドして S3 に配置し、CloudFront を無効化する(aws-apply のあと)
	scripts/deploy-web.sh

.PHONY: deploy
deploy: aws-apply aws-web ## インフラの作成・更新と SPA の公開をまとめて実行する

.PHONY: aws-destroy
aws-destroy: aws-init ## 実 AWS のリソースをすべて削除する(CONFIRM=yes が必要)
	@test "$(CONFIRM)" = yes || { echo "実 AWS のリソースをすべて削除します。実行するなら: make aws-destroy CONFIRM=yes" >&2; exit 1; }
	$(AWS_TF) destroy $(AWS_VARS)

##@ ホストにツールを入れる開発方式(scripts/up.sh)

.PHONY: dev
dev: ## Vite の開発サーバー(ホットリロード。scripts/up.sh のあと)
	scripts/dev.sh
