# CLAUDE.md

このファイルは、このリポジトリで作業する Claude(および開発者)向けの前提・決定事項・作業ルールをまとめたものです。
作業開始時に最初に読み、決定事項を変えたときは必ず更新してください。

## プロジェクト概要

- 名称: okuru(仮称。Q1 参照)
- 一言で: 有効期限・ダウンロード回数・パスワードを指定できる、セルフホスト可能なファイル受け渡しサービス
- 目的: フルスタックエンジニア転職用のポートフォリオ。「実際に使われるアプリ」であることが重要
- 必須要件:
  1. AWS アカウントなしで、ローカルの Floci(AWS エミュレータ)だけで全機能が動く(`docker compose up` と `terraform apply` で完結)
  2. 同じ Terraform で本物の AWS にもデプロイできる(エンドポイント設定の切替だけで済む)
  3. 作者が自分の仕事で実際に使い、公開版を小さく運用する

## 現在の状況

- フェーズ: 1〜3 の実装は完了(`scripts/smoke.sh` 全項目合格。cleanup と finalize も Floci で確認済み)。GitHub Actions も全ジョブが緑(2026-12-16)。次は Phase 4 の残り
- ローカルでは、ダウンロード時に Firefox のコンソールへ「insecure connection」の警告が出る(Floci の URL が http のため。実 AWS では出ない。無視してよい)
- 起動: `docker compose up --build` だけで、Floci、Lambda のビルド、`terraform apply`(`setup` サービス)、SPA の配信(`web` サービス。http://localhost:5173)まで済む。ホストに必要なのは Docker のみ。初期化は `docker compose down -v`
- 開発の流れ(ホストにツールを入れる方式。上の方式とは Terraform の状態が別なので併用しない): `scripts/up.sh` → `scripts/smoke.sh <API の URL>`(API の通し確認。Docker 方式では `http://localhost:5173`)、`scripts/dev.sh`(Vite 開発サーバー。`/api` を Floci に中継)
- スパイク結果(2026-12-15): 必須 S1〜S9 は S4 以外が合格。S4(署名済み `Content-Length` の強制)は Floci が非対応で、`complete` の `HeadObject` 検証をフォールバックに採用。推奨 S10〜S16 もすべて合格。詳細は `docs/floci-spike.md`
- 次の作業:
  1. Phase 4 の残り。通知メール(SNS → `mailer` → SES)、`envs/aws`、`modules/web`、`scripts/deploy-web.sh` は作成済みで、`envs/aws` は `validate` まで確認(実 AWS への `apply` は未実施。未検証の点は `docs/architecture.md`)。UI 改善、E2E(Playwright)、README は完了。残りは実 AWS へのデプロイと公開運用
- `scripts/spike/` は検証用の捨ててよいコード(Phase 1 の実装は `backend/`、`infra/`、`web/`)

## ドキュメント一覧

| ファイル | 内容 |
|---|---|
| `docs/requirements.md` | 要件(機能、非機能、スコープ外、制限値) |
| `docs/architecture.md` | 構成、フロー、セキュリティ、デプロイ、テスト戦略 |
| `docs/data-model.md` | DynamoDB のテーブル設計、アクセスパターン、条件式 |
| `docs/api.md` | HTTP API 仕様(エンドポイント、エラー形式) |
| `docs/floci-spike.md` | Floci で動くかの事前検証チェックリストと結果記録 |
| `docs/roadmap.md` | フェーズ別タスクと完了条件 |
| `compose.yaml` | Floci 起動用の最小構成 |

## 確定した決定事項

変更したい場合は、実装前にユーザーへ確認すること。

| ID | 決定 | 理由 |
|---|---|---|
| D1 | MVP ではアカウントなし。アップロード時に「管理トークン」を発行し、管理操作はそのトークンで行う | Cognito 依存を避けて最短で動かす。アカウントは Phase 5 |
| D2 | バックエンドは Go。AWS Lambda(`provided.al2023`)で動かす。アーキテクチャは変数化し、既定は x86_64 | コールドスタートが速い。ローカルの Docker 実行との互換性を優先 |
| D3 | フロントは Svelte + TypeScript + Vite の SPA | 実装が軽く、アップロード進捗や暗号化の UI を作りやすい |
| D4 | IaC は Terraform。`infra/terraform/envs/local`(Floci)と `envs/aws` を分け、モジュールに環境分岐を書かない | 同じコードで両環境へデプロイできることを示す |
| D5 | DB は DynamoDB(`files` と `events` の 2 テーブル)。RDS は使わない | 要件が単純で、条件付き更新による同時実行制御を見せられる |
| D6 | ダウンロード回数は、presigned GET URL を発行した時点で消費する | URL 発行後に実際の転送が成功したかは検知できないため |
| D7 | 期限の判定はアプリ側が正。DynamoDB TTL と S3 Lifecycle は後始末のバックストップ | TTL の削除は遅延する(AWS では最大 48 時間ほど) |
| D8 | S3 のオブジェクトキーは `files/{id}`。元のファイル名はキーに含めず、DynamoDB に保存する | 特殊文字や推測を避ける。ダウンロード時に Content-Disposition で付与 |
| D9 | E2E 暗号化は v2。ただし `encrypted` 属性は最初からデータモデルに持つ | 後から入れても移行が不要になる |
| D10 | ドキュメントは日本語。README は公開時に英語を併記する | 面接官が英語読者の場合に備える |
| D11 | アップロードの確定(pending → active)は、クライアントが呼ぶ `complete` API が行う。S3 イベント → SQS → Lambda の非同期ワーカーは、SHA-256 計算やスキャンなどの後処理用(Phase 3) | Floci の S3 イベント対応に MVP が依存しないようにする |

## 未決事項

スパイクや実装の中で、理由を添えて決めてここを更新すること。

| ID | 論点 | 現時点の方針 |
|---|---|---|
| Q1 | プロジェクト名 | 仮称 `okuru`。公開前に決める |
| Q2 | API の公開方式 | **確定**: API Gateway HTTP API(Lambda proxy、payload 2.0)。Floci で動作を確認済み(S9)。フォールバックは不要 |
| Q3 | 通知手段 | SNS トピックに発行し、本番では SES でメール送信。api → SNS → `mailer` Lambda → SES。Floci でも同じ経路で動作確認済み(S11 と Phase 4 の追加検証)。`APP_NOTIFY_TOPIC_ARN` 未設定ならログ出力のみ |
| Q4 | 最大ファイルサイズ | 既定 100 MB(設定で変更可能) |
| Q5 | フロントの配信 | AWS では S3 + CloudFront。ローカルでは `vite preview` か nginx コンテナ |
| Q6 | ライセンス | **確定**: MIT(著作権者 `guitarinchen`)。`LICENSE` を追加済み |
| Q7 | 公開版の運用範囲 | 招待制(管理者がアップロード用の合言葉を配る)から始める |

## 技術スタック

- Backend: Go 1.2x、AWS SDK for Go v2、Lambda(`provided.al2023`)
- Frontend: Svelte、TypeScript、Vite
- IaC: Terraform(AWS provider)
- Local AWS: Floci(Docker)
- CI: GitHub Actions(Floci を `docker compose` で起動して統合テスト。Lambda の起動に Docker ソケットが要るため、サービスコンテナは使えない)
- CLI(Phase 5): Rust または Go

## ディレクトリ構成(目標)

```
okuru/
├── CLAUDE.md
├── README.md
├── compose.yaml
├── docs/
├── infra/terraform/
│   ├── modules/            # storage, api, workers, web など
│   └── envs/{local,aws}/
├── backend/                # Go
│   ├── cmd/{api,cleanup,finalize}/
│   └── internal/{domain,store,handler,notify}/
├── web/                    # Svelte SPA
├── cli/                    # Phase 5
├── scripts/                # 開発用スクリプト
└── .github/workflows/
```

## ローカル環境の前提(2026-12-15 時点の Floci README に基づく)

- イメージは `floci/floci:latest`(旧 `hectorvent/floci` は更新停止)
- ポートは 4566。認証情報は任意(`test` / `test`)、リージョンも任意(既定 us-east-1)
- Web コンソールは http://localhost:4566/_floci/ui
- コンテナ間でエンドポイント URL を解決する場合は `FLOCI_HOSTNAME` を設定する
- 内容は変わっている可能性があるので、スパイク時に公式 README を再確認すること
- スパイクで判明した設定(`compose.yaml` に反映済み): Docker ソケットのマウント(Web コンソールと Lambda 起動に必須)、`FLOCI_STORAGE_MODE=persistent`(既定の `memory` は再起動で全消去)
- Floci は Lambda に `AWS_ENDPOINT_URL=http://localhost.floci.io:4566` を注入する。presigned URL の署名にもこのホストを使う(ブラウザからも届く)。Firefox の HTTPS-Only Mode では、このホストの例外設定が必要
- Floci は presigned URL の署名検証が緩い(`Content-Length` 不一致も受理)。署名はコードで正しく付け、実 AWS でも確認する
- 詳細は `docs/architecture.md` の「ローカル(Floci)の注意点」

## 開発ルール

- コミットは Conventional Commits(説明文は日本語。「Claude への作業指示」を参照)。シークレットはコミットしない(ローカルの `test` 認証情報以外は `.env` に置き、gitignore する)
- Go: `go vet`、`golangci-lint`、`go test ./...` が通ること。ドメイン層は AWS SDK に依存させず、インターフェース越しに DynamoDB や S3 を呼ぶ
- よく使うコマンド(起動、テスト、lint、E2E)は `Makefile` にまとめてある。`make help` で一覧を出せる。コマンドを増やしたら Makefile と README の「テスト」も更新する
- TypeScript: `strict`、ESLint、Prettier、`svelte-check`
- Terraform: `terraform fmt`、`terraform validate`、tflint
- 設計を変えたら、docs とこのファイルを同じコミットで更新する
- テスト方針は `docs/architecture.md` の「テスト戦略」に従う

## Claude への作業指示

- 作業開始時に、このファイル、`docs/roadmap.md` の現在フェーズ、関連する docs の順に読む
- 決定事項(D*)を覆す提案は、実装の前にユーザーへ確認する
- Floci で動かない機能が見つかったら、場当たりの回避策を入れず、`docs/floci-spike.md` に記録してフォールバックを提案する
- 完了したタスクは `docs/roadmap.md` のチェックボックスを更新する
- ユーザーへの応答は日本語。コードと識別子は英語
- コード内のコメントは日本語で書く(Go の doc コメント、Terraform、シェルスクリプト、Svelte/TS を含む)。識別子、ログやエラーのメッセージ文字列は変えない。半角文字と全角文字の間には半角スペースを入れる
- コミットメッセージは日本語。Conventional Commits の type と scope(`feat(web):` など)は英語のまま、説明文を日本語で書く。半角文字と全角文字の間には半角スペースを入れる(例: `feat(web): 管理画面に Playwright の E2E テストを追加`)
