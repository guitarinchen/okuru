# Floci 事前検証(スパイク)

目的: 設計が前提にしている機能が、Floci 上で動くかを、実装前に 1〜2 日で確認する。
結果は「結果」列に記録し、動かないものは「フォールバック」に切り替えて、`CLAUDE.md` の未決事項と `docs/architecture.md` を更新する。

## 0. 準備

1. 公式 README(https://github.com/floci-io/floci)で、現行のイメージ名、対応サービス、既知の制約を確認する。
2. 起動する。

```sh
docker compose up -d          # ルートの compose.yaml(floci/floci:latest, ポート 4566)
export AWS_ENDPOINT_URL=http://localhost:4566
export AWS_DEFAULT_REGION=us-east-1
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
aws s3 mb s3://spike-bucket
aws dynamodb list-tables
```

3. Web コンソール(http://localhost:4566/_floci/ui)でリソースが見えることを確認する。
4. 検証用のコードは `scripts/spike/` に置く(捨ててよい)。

## 1. Terraform の接続

プロバイダーの設定例(`envs/local`)。サービスごとにエンドポイントを指定する。

```hcl
provider "aws" {
  region                      = "us-east-1"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  s3_use_path_style           = true

  endpoints {
    s3         = "http://localhost:4566"
    dynamodb   = "http://localhost:4566"
    lambda     = "http://localhost:4566"
    apigateway = "http://localhost:4566"
    apigatewayv2 = "http://localhost:4566"
    sqs        = "http://localhost:4566"
    sns        = "http://localhost:4566"
    iam        = "http://localhost:4566"
    scheduler  = "http://localhost:4566"
    events     = "http://localhost:4566"
    ssm        = "http://localhost:4566"
  }
}
```

- 使用するプロバイダーのバージョンによって、指定できるキーや `AWS_ENDPOINT_URL` の扱いが異なる。公式ドキュメントで確認すること。

## 2. チェックリスト

優先度: 必須(動かないと設計変更)/ 推奨(動かなくても迂回できる)。

| ID | 優先度 | 確認項目 | 合格基準 | 動かない場合のフォールバック | 結果 |
|---|---|---|---|---|---|
| S1 | 必須 | Terraform で S3、DynamoDB、IAM、Lambda が作成できる | `terraform apply` と `destroy` が通る | `aws` CLI や SDK でのセットアップスクリプトを併用(ただし IaC の訴求力が下がるので、最後の手段) | `apply` は合格(9 リソース: S3、DynamoDB+TTL、IAM ロール、Lambda、HTTP API 一式。`scripts/spike/s1_s8_s9.sh`)。`destroy` も合格(9 リソース)。ただし S3 バケットは `force_destroy = true` が必要(実 AWS と同じ挙動。`envs/local` に反映すること) |
| S2 | 必須 | DynamoDB の条件付き更新(属性同士の比較 `download_count < max_downloads` を含む) | 条件を満たさない更新が `ConditionalCheckFailedException` になる | 条件を単純化(読み出して比較し、バージョン番号で楽観ロック) | 合格(2026-12-15、`scripts/spike/s2_s3.sh`)。並行実行下の原子性は Phase 2 の並行性テストで確認 |
| S3 | 必須 | DynamoDB の GSI(スパースインデックス、`<=` の範囲クエリ) | `gsi1pk = SWEEP AND gsi1sk <= now` で期待どおり取得でき、`gsi1pk` を外すと結果から消える | `Scan` に切り替え(ローカル専用の割り切り) | 合格(2026-12-15、`scripts/spike/s2_s3.sh`) |
| S4 | 必須 | S3 の presigned PUT(`Content-Length` を署名に含める)をブラウザから実行できる | ブラウザから PUT でき、署名したサイズ以外は拒否される | サイズ検証を `complete` の `HeadObject` のみに依存し、不一致なら削除 | **不合格(Floci)**: 署名済み `Content-Length`(5 バイト)に 10 バイトを PUT しても 200 で受理され、保存される(curl、`scripts/spike/put_check.sh`)。実 AWS は 403 で拒否する。**フォールバックを採用**: `complete` で `HeadObject` の `ContentLength` を検証し、不一致なら削除して `400`。ローカルでは署名での強制に依存しない。ブラウザ(Firefox)でも同じ結果(サイズ不一致の PUT が 200)を確認 |
| S5 | 必須 | S3 の presigned GET(`ResponseContentDisposition` 付き)をブラウザから開ける | 日本語ファイル名で正しくダウンロードされる | Content-Disposition をオブジェクトのメタデータに付与して代替 | 部分合格(curl): `response-content-disposition` が反映される。Go SDK で署名した URL(Lambda 内で生成)でも、日本語ファイル名(RFC 5987)の `Content-Disposition` が返る。ただし署名なしで付けても 200(実 AWS は 403)で、Floci は署名検証が緩い。**ブラウザ(Firefox)でも、日本語ファイル名・中身ともにアップロードしたままダウンロードできた(合格)** |
| S6 | 必須 | presigned URL のホスト名がブラウザから到達できる | URL のホストがブラウザから解決でき、コンテナ内の Lambda が生成した URL でも動く | `FLOCI_HOSTNAME` や、署名用の別エンドポイント設定(公開用エンドポイントを指定) | 部分合格(curl): Lambda 内のエンドポイントに `http://localhost.floci.io:4566`(Floci が Lambda に `AWS_ENDPOINT_URL` として注入する値)を使うと、Lambda → Floci が通り、Lambda が生成した presigned URL をホストから 200 で取得できる。`host.docker.internal:4566` ではホストから解決できず不可。設計: Lambda は署名用エンドポイントを環境変数で受け取る(ローカルは `localhost.floci.io:4566`、AWS は未設定)。ブラウザ(Firefox)からも到達できた。**ただし Firefox の HTTPS-Only Mode は `localhost` と `127.0.0.1` 以外の `http://` を昇格またはブロックするため、`localhost.floci.io` を HTTPS-Only の例外にする必要がある**(未設定だと「クロスオリジン要求をブロックしました」と表示される)。README に記載すること。署名用エンドポイントを `localhost:4566` にする案は、Lambda コンテナ内から届かないため複雑になり、採用していない |
| S7 | 必須 | S3 バケットの CORS 設定が反映される | ブラウザから PUT / GET で CORS エラーが出ない(`ETag` も参照できる) | Floci 側の CORS 設定の有無を確認。なければ、開発用にプロキシ経由にする | 部分合格(curl): CORS 設定は反映され、preflight と GET に `Access-Control-Allow-Origin` と `Expose-Headers: ETag` が付く。ブラウザ(Firefox)からのクロスオリジン PUT が通り、JS から `ETag` を読めることを確認(合格) |
| S8 | 必須 | Lambda(Go、`provided.al2023`)をデプロイして呼び出せる | `aws lambda invoke` が成功し、環境変数が渡り、DynamoDB と S3 にアクセスできる | コンテナイメージ形式に切り替え。最悪は素の HTTP サーバーとして動かす(Q2) | 合格。`provided.al2023`(x86_64)の zip で動作。環境変数、DynamoDB、S3 へのアクセスを確認。初回は ECR からイメージを pull するため遅い。Floci が `AWS_ENDPOINT_URL=http://localhost.floci.io:4566`、`FLOCI_HOSTNAME`、`FLOCI_ENDPOINT` を Lambda に注入する |
| S9 | 必須 | HTTP の入口(API Gateway HTTP API)から Lambda を呼べる | `curl` で `/api/health` が 200 を返す | API Gateway REST API → Lambda Function URL → 素の HTTP サーバー、の順に切り替え | 合格(HTTP API v2、`ANY /{proxy+}`、payload 2.0)。呼び出し URL は `http://localhost:4566/restapis/{api_id}/$default/_user_request_/api/health`。`{id}.execute-api` 形式などは試していない(Q2 は API Gateway HTTP API で確定してよい) |
| S10 | 推奨 | EventBridge Scheduler(`rate(5 minutes)`)で Lambda を起動できる | 一定間隔で `cleanup` が呼ばれる | EventBridge Rules(`events`)で代替。最悪はローカルで cron ループのコンテナ | 合格(ターゲットは SQS で検証、`scripts/spike/s10_s12.sh`)。`rate(1 minute)` のスケジュールが作成の約 1 秒後に発火し、`Input` の内容がキューに届いた(Floci のログに `Fired schedule`)。Lambda ターゲットは未検証(同じ仕組み)。`scheduler` 用の IAM ロールが必要 |
| S11 | 推奨 | SNS への publish と、購読先の動作 | publish が成功する(ローカルではログ出力で代替してよい) | `notify` をインターフェースにして、ローカルは標準出力実装を使う | 合格。トピックの作成、SQS への購読、publish、購読先キューへの配信まで動作。SES は Phase 4 で検証(下記「Phase 4 の追加検証」) |
| S12 | 推奨 | S3 ObjectCreated → SQS → Lambda | アップロードで SQS にメッセージが届き、Lambda が起動する | Phase 3 の `finalize` を `complete` API 内の同期処理にする | S3 → SQS は合格。`ObjectCreated:Put` が届き、prefix フィルター(`files/`)も効く。通知設定の直後に `s3:TestEvent` が届く(実 AWS と同じ)ため、`finalize` は `Records` のないメッセージを無視すること。SQS → Lambda(event source mapping)は未検証 |
| S13 | 推奨 | DynamoDB TTL | TTL 属性が設定でき、(即時でなくても)期限後に項目が消える | TTL に依存しない設計なので、そのまま進める | 設定は合格(`TimeToLiveStatus: ENABLED`)。期限切れ項目も削除された(書き込み直後は残存、約 30 分後の再確認でテーブルが存在する状態で項目なしを確認)。TTL の削除は即時ではない(実 AWS と同様) |
| S14 | 推奨 | S3 Lifecycle ルール | ルールが作成できる(実際の削除を確認できなくてもよい) | ルールの定義は Terraform に残し、ローカルでは確認しない | 合格(ルールの作成と取得)。PUT の応答に `x-amz-expiration: ... rule-id="expire-files"` が付き、ルールがオブジェクトに適用されている。実削除は未確認 |
| S15 | 推奨 | SSM Parameter Store(ソルトの保管) | パラメータの作成と取得ができる | ローカルは環境変数の固定値を使う | 合格(SecureString の作成と `--with-decryption` での取得) |
| S16 | 推奨 | 状態の永続化(コンテナ再起動後も残る) | `floci-data` ボリューム(当初は `./data/floci` の bind mount)で再起動後もリソースが残る | 起動のたびに `terraform apply` する運用にする | 合格(設定が必要)。既定の `FLOCI_STORAGE_MODE=memory` では再起動で全リソースが消える。`FLOCI_STORAGE_MODE=persistent`(他に `hybrid`、`wal`)を `compose.yaml` に設定すると、DynamoDB の項目、S3 のオブジェクト、SSM のパラメータが再起動後も残る。バケットの CORS 設定の永続化は未確認(`--force-recreate` で作り直した直後で、設定していなかった) |

## 3. 結果の記録

検証を終えたら、次を記入する。

- 実施日: 2026-12-15
- Floci のバージョン(イメージのタグまたはダイジェスト): `floci/floci:latest`(`sha256:8e4febf54c41f18b68d7970e81143fea68ed5f50c54688fae0f23a122587a7b5`)。Web コンソールは `floci/floci-ui:0.9.0`
- 動かなかった項目と、採用したフォールバック:
  - S4: 署名済み `Content-Length` が強制されない → `complete` で `HeadObject` のサイズ検証(不一致は削除して `400`)
  - ほか必須項目(S1〜S3、S5〜S9)は合格。推奨項目(S10〜S16)もすべて合格(S12 の SQS → Lambda と、Scheduler の Lambda ターゲットは未検証)
- 設計への影響(`docs/architecture.md`、`CLAUDE.md` の更新箇所):
  - Q2: API Gateway HTTP API で確定(Lambda proxy、payload 2.0、`ANY /{proxy+}`)
  - `complete` API は `HeadObject` でサイズを検証する(Floci では必須。実 AWS でも多層防御として残す)
  - presigned URL のエンドポイント: Lambda には Floci が `AWS_ENDPOINT_URL=http://localhost.floci.io:4566` を注入する。署名に使い、ブラウザからも届く。アプリは環境変数で受け取り、AWS では未設定にする
  - `compose.yaml`: Docker ソケットのマウント(Web コンソールと Lambda 起動に必須)と `FLOCI_STORAGE_MODE=persistent`
  - `envs/local` の S3 バケットは `force_destroy = true`
  - `finalize` は `s3:TestEvent`(`Records` なし)を無視する
  - Scheduler 用の IAM ロールが必要
- 気づいた制約や、Floci へのフィードバック(Issue を立てたか):
  - Floci は presigned URL の署名検証が緩い(署名なしの `response-*` パラメータや、`Content-Length` の不一致を受理する)。ローカルで通っても実 AWS で落ちる可能性があるので、署名はコードで正しく付け、実 AWS でも確認すること
  - Firefox の HTTPS-Only Mode は `localhost.floci.io` への `http://` を昇格またはブロックする。例外設定が必要(README に記載)
  - Lambda の初回起動は、ECR イメージの pull で遅い
  - `aws_s3_bucket_lifecycle_configuration` の作成に約 55 秒かかる(`terraform apply` 時。機能には影響しない)
  - SQS の長いポーリング(`wait-time-seconds`)が待機しない
  - Issue は未作成

### Phase 4 の追加検証

- SES(API v2)は Floci で動く: `CreateEmailIdentity` と `SendEmail` が成功する。未検証の送信元は AWS と同じく `MessageRejected`(Email address is not verified)になる。
- SNS → Lambda(`mailer`)の購読と、Lambda から Floci の SES への送信も動く(`scripts/smoke.sh` で確認)。
- 制約: Floci で送信したメールを取り出す手段は確認していない。`mailer` のログ(`notification e-mail sent`)で成功を判断する。
- 制約と回避: `skip_requesting_account_id = true` のとき、`aws_sesv2_email_identity` の ARN はアカウント ID が空になり、Floci がタグの取得を `ResourceArn is not the expected format` で拒否する。アカウント ID の取得を有効にすると、他のリソースの ID が変わって `apply` が壊れる。このため `envs/local` では `terraform_data` + `aws sesv2 create-email-identity` でアイデンティティを作る。モジュールには環境分岐を入れていない(D4)。

## 4. 判断基準

- 必須(S1〜S9)がすべて合格、または許容できるフォールバックがある → Phase 1 に進む。
- 必須のうち複数が動かない → Floci の代替(LocalStack など、互換エミュレータ)を検討し、ユーザーに相談する。Terraform と Lambda の構成は変えずに済む設計になっている。
- 推奨が動かない → フォールバックを採用し、Phase 3 の内容を調整する。
