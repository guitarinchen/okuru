# okuru

[![ci](https://github.com/guitarinchen/okuru/actions/workflows/ci.yaml/badge.svg)](https://github.com/guitarinchen/okuru/actions/workflows/ci.yaml)

[English](README.md) | **日本語**

有効期限・ダウンロード回数・パスワードを指定できる、セルフホスト可能なファイル受け渡しサービスです。アップロードして共有リンクを渡すだけで、不要になったファイルは自動で消えます。

[Floci](https://github.com/floci-io/floci)(ローカル AWS エミュレータ)の上で**手元のマシンだけで全機能が動き**、**同じ Terraform** で本物の AWS にもデプロイできます。

> ステータス: 機能一式(Phase 1〜3 とメール通知)はローカルで動作し、テストで確認済みです。AWS 環境(`envs/aws`)は `validate` まで通っていますが、実際の AWS アカウントへの `apply` は未実施です([ステータス](#ステータス)を参照)。

![okuru のデモ: パスワードと回数制限つきでアップロードし、ダウンロード、管理、削除まで](docs/assets/demo.ja.gif)

## 特徴

- アカウント不要。アップロードすると、共有リンクと自分だけの管理リンクが発行されます。
- 有効期限(1 時間〜7 日)、最大ダウンロード回数、任意のパスワード(argon2id)。
- 情報を漏らさないパスワード保護: 正しいパスワードを入れるまで、ファイル名とサイズは表示しません。5 回失敗すると 15 分ロックします。
- 管理画面で、状態、ダウンロード履歴(IP アドレスはソルト付きハッシュのみ保存)の確認と即時削除ができます。
- ダウンロードのたびに、送信者へメールで通知します(SNS → Lambda → SES)。
- 期限切れ、回数超過、放棄されたアップロードを自動で削除します。
- ファイルはブラウザと S3 の間で presigned URL により直接転送します。Lambda は中身を通しません。

## クイックスタート(ローカル、AWS アカウント不要)

必要なもの: Docker(Compose)のみです。ホストに他のツールは要りません。

```sh
docker compose up --build
```

初回はイメージのビルド、Lambda のコンパイル、Floci への Terraform 適用を行うので数分かかります。ログに `Ready` と出たら <http://localhost:5173> を開きます。状態は Docker のボリュームに残るため、2 回目以降は速く起動します。すべて初期化するには `docker compose down -v` を実行します。

開発時は、ホストにツール(Terraform 1.6 以上、Go、`zip`、Node.js、AWS CLI)を入れて動かすこともできます。`scripts/up.sh` で Floci の起動と Terraform の適用を、`scripts/dev.sh` で Vite のホットリロード付き UI を起動します。2 つの方式は Terraform の状態が別なので、どちらか一方だけを使ってください。

API の通し確認(約 2 分。大半は期限切れの待ち時間です。`curl` と `jq` が必要で、どちらの方式で起動していても使えます):

```sh
scripts/smoke.sh                  # SKIP_CLEANUP=1 で待ち時間を省略
```

デモ GIF(日本語版は `docs/assets/demo.ja.gif`、英語版は `demo.gif`)は `cd web && npm run demo` で生成します。Playwright で実際の UI を操作します。日本語フォントがない環境でも、Noto Sans JP(`@fontsource/noto-sans-jp`)を読み込んで描画します。

メールの注意: Floci の SES は `SendEmail` を受け付けますが、実際には配送しません。そのため、ローカルではダウンロード通知が受信箱に届くことはありません。通知の経路(API → SNS → `mailer` Lambda → SES)が動いたかは、Lambda のログで確認できます。

```sh
docker compose run --rm setup aws logs filter-log-events \
  --log-group-name /aws/lambda/okuru-local-mailer \
  --endpoint-url http://floci:4566 --query 'events[].message' --output text
```

`notification e-mail sent` が出ていれば、SES の呼び出しは成功しています。実際に届けるには、実 AWS にデプロイして SES の送信元を検証する必要があります(後述)。

Firefox の注意: Floci の presigned URL は `http://localhost.floci.io:4566` を使います。HTTPS-Only Mode で遮断されるため、このホストを例外に追加してください。ダウンロード時にコンソールへ出る「insecure connection」の警告は、ローカルだけで出るもので無視して構いません(AWS では出ません)。

## アーキテクチャ

```mermaid
flowchart LR
    SPA["Web SPA (Svelte)"]
    subgraph AWS["AWS / Floci"]
      APIGW["API Gateway (HTTP API)"] --> API["Lambda: api (Go)"]
      API --> DDB[("DynamoDB<br/>files / events")]
      API -->|"presign / Head / Delete"| S3[("S3")]
      API -->|"publish"| SNS["SNS"] --> MAIL["Lambda: mailer"] --> SES["SES"]
      SCH["Scheduler (5 分)"] --> CLN["Lambda: cleanup"] --> DDB
      CLN --> S3
      S3 -->|"ObjectCreated"| SQS["SQS"] --> FIN["Lambda: finalize (SHA-256)"] --> DDB
    end
    SPA -->|"/api/*"| APIGW
    SPA -->|"PUT / GET (presigned)"| S3
```

AWS では、CloudFront が S3 から SPA を配信し、`/api/*` を API Gateway に転送します。すべてが 1 つのドメインに収まります。
詳細: [docs/architecture.md](docs/architecture.md)

## 設計判断

全一覧は [CLAUDE.md](CLAUDE.md)(D1〜D11)にあります。説明できる主なものは次のとおりです。

- **ダウンロード回数は、URL の発行時に原子的に消費する。** DynamoDB の条件付き `UpdateItem` が、状態・期限・上限・ロックを 1 回の書き込みで確認します。テストでは、上限 5 回に並列でリクエストし(ユニットテストは 50 並列、Floci に対しては 20 並列)、成功がちょうど 5 件になることを確認しています。発行時に数えるのは意図的です。転送が成功したかどうかは、サーバーからは分からないためです(D6)。
- **パスワードの確認は、回数の消費より先。** 誤ったパスワードではダウンロード回数を消費しません。失敗回数も原子的に数えるので、並列に試行しても 5 回の上限を超えません。
- **期限の判定はアプリが正。TTL と S3 Lifecycle は後始末のバックストップ**(D7)。DynamoDB の TTL は最大 48 時間ほど遅れます。
- **cleanup は S3 のオブジェクトを先に消し、そのあとレコードを削除済みにする。** 途中で失敗しても再実行され、孤児オブジェクトが残りません。スパース GSI により、掃除は期限が来うるファイルだけを読みます。
- **管理トークン**は `{id}.{secret}` の形式で、`secret` の SHA-256 だけを保存し、定数時間で比較します。
- **データ経路に Lambda を置かない。** presigned URL により、ファイルが Lambda や API Gateway を通らず、ペイロード上限(10 MB / 6 MB)の影響を受けません。
- **Terraform のモジュールに環境分岐を書かない**(D4)。`envs/local` と `envs/aws` の違いは、プロバイダと環境固有のリソースだけです。

### Floci で分かったこと

Floci は優れたエミュレータですが、AWS そのものではありません。判明した点とフォールバックは [docs/floci-spike.md](docs/floci-spike.md) に記録しています。たとえば Floci は署名済みの `Content-Length` を強制しないため、`complete` で `HeadObject` によりサイズを検証します(AWS でも多層防御として残しています)。

## テスト

```sh
make up                # ローカル環境を起動する(Docker のみ)
make check             # lint、ユニットテスト、ビルド(スタックは不要)
make test              # Go のユニットテスト(domain、handler、workers)
make test-integration  # Floci に対する Go の統合テスト(make up のあと)
make smoke             # API の通し確認(make up のあと。SKIP_CLEANUP=1 で期限切れの待ちを省略)
make e2e-install       # 初回のみ: Playwright 用の Chromium を入れる
make e2e               # ローカル環境に対するブラウザ E2E(Playwright。make up のあと)
make help              # ターゲットの一覧
```

ホストには Go、Node.js、Terraform が必要です(ローカル環境の起動だけなら Docker のみ)。各ターゲットは薄いラッパーなので、中の `go test` や `npm run` を直接実行しても構いません。

CI([.github/workflows/ci.yaml](.github/workflows/ci.yaml))は、lint、ユニットテスト、`terraform validate` と `tflint` を実行し、Docker Compose で Floci を起動して統合テストとスモークテストを回します。

## AWS へのデプロイ

```sh
make aws-plan DOMAIN_NAME=files.example.com HOSTED_ZONE_ID=Z123...   # 変更内容の確認
make deploy   DOMAIN_NAME=files.example.com HOSTED_ZONE_ID=Z123...   # インフラと SPA
```

`make deploy` は、Lambda のビルド、`terraform apply`(確認あり)、SPA の公開(`scripts/deploy-web.sh`)を順に行います。Graviton なら `ARCH=arm64` を、すべて削除するなら `make aws-destroy CONFIRM=yes` を指定します。値は `infra/terraform/envs/aws/terraform.tfvars`(Git の管理外)に書くこともできます。

Route 53 のホストゾーンが必要です。SES は最初サンドボックス(検証済みの宛先のみ)で、本番アクセスの申請が要ります。手順と未確認事項: [docs/architecture.md](docs/architecture.md#aws-へのデプロイ手順)

## ステータス

| 領域 | 状態 |
|---|---|
| アップロード、ダウンロード、パスワード、ロック、管理、削除 | 完了(ローカルでテスト済み) |
| cleanup、SHA-256 の finalize、メール通知 | 完了(ローカルでテスト済み) |
| CI(GitHub Actions) | 完了。全ジョブが緑(lint、テスト、Floci 統合テスト、E2E) |
| `envs/aws`(CloudFront、ACM、SES ドメイン) | 作成して validate 済み。**実際の AWS アカウントには未適用** |
| UI(進捗表示、ドラッグ&ドロップ、レスポンシブ、日英切替)、ブラウザ E2E テスト | 完了(ローカルでテスト済み) |
| E2E 暗号化、CLI、マルチパートアップロード | 後日(Phase 5) |

ロードマップ: [docs/roadmap.md](docs/roadmap.md)

## ドキュメント

ドキュメントは日本語です(D10)。

- [要件](docs/requirements.md) · [アーキテクチャ](docs/architecture.md) · [データモデル](docs/data-model.md) · [API 仕様](docs/api.md) · [Floci 事前検証](docs/floci-spike.md) · [ロードマップ](docs/roadmap.md)

## ライセンス

[MIT](LICENSE)
