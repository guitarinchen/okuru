# アーキテクチャ

## 1. 全体像

```mermaid
flowchart LR
    subgraph Client
      SPA["Web SPA (Svelte)"]
    end
    subgraph AWS["AWS / Floci (localhost:4566)"]
      APIGW["API Gateway (HTTP API)"]
      API["Lambda: api (Go)"]
      DDB[("DynamoDB<br/>files / events")]
      S3[("S3<br/>files bucket")]
      SNS["SNS: notify topic"]
      SCH["EventBridge Scheduler<br/>rate(5 minutes)"]
      CLN["Lambda: cleanup (Go)"]
      SQS["SQS: finalize queue<br/>(Phase 3)"]
      FIN["Lambda: finalize (Go)<br/>(Phase 3)"]
    end
    SPA -->|"/api/*"| APIGW --> API
    API --> DDB
    API -->|"presign / Head / Delete"| S3
    API -->|"publish"| SNS
    SPA -->|"PUT / GET (presigned)"| S3
    SCH --> CLN --> DDB
    CLN --> S3
    S3 -->|"ObjectCreated"| SQS --> FIN --> DDB
```

- ファイルの転送は、ブラウザと S3 の間で presigned URL を使って直接行う。Lambda はファイルの中身を通さない。
- API は「誰に、いつ、どの条件で URL を発行するか」だけを判断する。
- 期限の判定はアプリ側が正とする(決定 D7)。TTL と S3 Lifecycle は後始末のバックストップ。

## 2. コンポーネント

| コンポーネント | 役割 | 備考 |
|---|---|---|
| Web SPA | アップロード UI、ダウンロード UI、管理 UI | Svelte + TS + Vite |
| Lambda `api` | HTTP API のハンドラ(`docs/api.md`) | ハンドラは `net/http` 互換で書き、Lambda アダプタ経由で動かす。ローカルでは素の HTTP サーバーとしても動かせる(Q2 のフォールバック) |
| Lambda `cleanup` | 期限切れ、回数超過、失効、放棄された pending の削除 | Scheduler から 5 分おきに起動 |
| Lambda `finalize`(Phase 3) | S3 イベントを受けて SHA-256 計算などの後処理 | SQS 経由 |
| DynamoDB `files` / `events` | メタデータと履歴 | `docs/data-model.md` |
| S3 | ファイル実体 | 非公開、SSE-S3、CORS、Lifecycle |
| SNS + Lambda `mailer` + SES | ダウンロード通知 | api が SNS に発行し、`mailer` が購読して SES で送信する。Floci でも同じ経路で動く(SES の送信元は検証済みアイデンティティが必要)。`APP_NOTIFY_TOPIC_ARN` が未設定の環境では、ログ出力だけを行う |

## 3. 主要フロー

### 3.1 アップロード

```mermaid
sequenceDiagram
    participant B as Browser
    participant A as API (Lambda)
    participant D as DynamoDB
    participant S as S3
    B->>A: POST /api/uploads (filename, size, expiresIn, maxDownloads, password?)
    A->>A: 入力検証、ID と管理トークンを生成
    A->>D: PutItem (status=pending, expires_at=now+1h)
    A->>S: presign PUT (Content-Length を署名に含める, 15 分)
    A-->>B: 201 {id, shareUrl, manageToken, upload{url, headers}}
    B->>S: PUT (presigned)
    B->>A: POST /api/uploads/{id}/complete (Bearer manageToken)
    A->>S: HeadObject (size を検証)
    A->>D: 条件付き更新 pending → active、expires_at を再計算
    A-->>B: 200 {status: active}
```

- 検証に失敗した場合(サイズ不一致など)は、S3 のオブジェクトを削除し、`400` を返す。
- Floci は署名済み `Content-Length` を強制せず、不一致の PUT も受理する(スパイク S4)。そのため、サイズの強制は `complete` の `HeadObject` 検証が担う。実 AWS では署名による拒否が先に働き、この検証は多層防御になる。
- `complete` が呼ばれなかった pending は、1 時間後に `cleanup` が破棄する。
- 管理トークンはこのレスポンスでしか返さない(サーバーにはハッシュのみ保存)。

### 3.2 ダウンロード

```mermaid
sequenceDiagram
    participant B as Browser
    participant A as API (Lambda)
    participant D as DynamoDB
    participant S as S3
    participant N as SNS
    B->>A: GET /api/files/{id}
    A->>D: GetItem
    A-->>B: メタ情報(パスワード付きはファイル名・サイズを伏せる)
    B->>A: POST /api/files/{id}/download {password?}
    A->>D: GetItem、期限・状態・ロックを確認
    A->>A: パスワード検証(argon2id)
    A->>D: 条件付き更新で download_count を加算(回数・期限・状態を条件に含める)
    A->>D: events に download_issued を記録
    A->>S: presign GET (60 秒、Content-Disposition 付き)
    A-->>B: 200 {url, filename, size}
    A--)N: publish(best effort)
    B->>S: GET (presigned)
```

- パスワードが誤りの場合は `failed_attempts` を加算し、5 回でロックする。
- 最後のダウンロードを消費したら、`expires_at` を `now + 120 秒` に短縮し、すぐ掃除対象にする(失敗しても、回数の条件でダウンロードは止まる)。

### 3.3 削除(cleanup)

1. `files` の GSI1 を `gsi1pk = SWEEP` かつ `gsi1sk <= now` で Query する。
2. 各ファイルについて、S3 の `DeleteObject` を実行する(冪等)。
3. 成功したら DynamoDB を `status = deleted` に更新し、`gsi1pk` を外し、`ttl = now + 1 日` を設定する(墓標を残してから TTL で消す)。
4. 手順 2 と 3 の順序により、S3 に孤児オブジェクトが残らない。途中で失敗しても、次回の掃除で再実行される。

即時失効(`DELETE /api/files/{id}`)も、同じ削除ルーチンを呼ぶ。

バックストップとして、S3 の Lifecycle ルールで `files/` 配下を 8 日後に削除する。

### 3.4 非同期の後処理(Phase 3)

S3 の ObjectCreated イベントを SQS に送り、`finalize` Lambda が SHA-256 を計算して `files` に記録する。
同じ経路が、将来のウイルススキャンの差し込み口になる(スキャン結果が `clean` になるまでダウンロードを止める)。

- S3 の通知設定の直後に、`s3:TestEvent`(`Records` のないメッセージ)が SQS に届く。`finalize` は `Records` のないメッセージを無視する。

## 4. セキュリティ設計

- 共有 ID と管理トークンの秘密部分は、`crypto/rand` で 128 bit 以上、base64url で表現する。
- 管理トークンの形式は `{id}.{secret}`。保存するのは `secret` の SHA-256 ハッシュのみ。検証は定数時間比較。
- 管理トークンは `Authorization: Bearer` で送る。URL のパスやクエリには載せない(ログへの混入を防ぐ)。
- パスワードは argon2id でハッシュ化する。presigned URL にパスワードは含めない。
- presigned PUT は `Content-Length` を署名に含め、宣言したサイズ以外のアップロードを拒否する(実 AWS)。`complete` の `HeadObject` によるサイズ検証は必須で、Floci ではこれが唯一の強制になる。
- presigned GET は `ResponseContentDisposition` で `attachment; filename*=UTF-8''...` を指定する。
- S3 バケットは Block Public Access、SSE-S3、必要最小限の CORS(Web オリジンからの PUT / GET、`ETag` を公開)。
- IAM は Lambda ごとに最小権限にする(`api` は `PutObject` 用の presign と `HeadObject`、`GetObject` の presign と `DeleteObject`、`cleanup` は `DeleteObject` など)。
- レスポンスヘッダー: `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`。
- IP はソルト付きハッシュにして `events` に保存する。

## 5. デプロイ構成

| 環境 | AWS のエンドポイント | 設定の置き場所 |
|---|---|---|
| local | `http://localhost:4566`(Floci) | `infra/terraform/envs/local` |
| aws | 本物の AWS | `infra/terraform/envs/aws` |

- リソース定義は `infra/terraform/modules/*` に置き、環境ごとの違いは変数とプロバイダー設定だけで吸収する。
- ローカルの認証情報は `test` / `test`、リージョンは `us-east-1` を既定とする。

### ローカル(Floci)の注意点(スパイクの結果。詳細は `docs/floci-spike.md`)

- `compose.yaml` に、Docker ソケットのマウント(Web コンソールと Lambda の起動に必須。ローカル開発専用)と、`FLOCI_STORAGE_MODE=persistent`(既定の `memory` は再起動で全消去)が必要。
- API の呼び出し URL: `http://localhost:4566/restapis/{api_id}/$default/_user_request_/{path}`(HTTP API、`ANY /{proxy+}`、payload 2.0)。
- ブラウザは `localhost.floci.io:4566` に直接アクセスする。Firefox の HTTPS-Only Mode では、このホストを例外にする必要がある。
- Floci は presigned URL の署名検証が緩い。署名はコードで正しく付け、実 AWS でも確認する。
- `envs/local` の S3 バケットは `force_destroy = true`。Scheduler には IAM ロールが必要。
- Lambda の初回起動は、ランタイムイメージの pull で遅い。

### 環境変数(Lambda / ローカルサーバー共通)

| 名前 | 内容 | 既定値 |
|---|---|---|
| `AWS_ENDPOINT_URL` | ローカルのみ設定。Floci が Lambda に `http://localhost.floci.io:4566` を注入する。S3 クライアントはこれを使い、presigned URL もこのホストで署名する(ブラウザからも届く)。S3 は `UsePathStyle` | 未設定(AWS) |
| `APP_FILES_BUCKET` | S3 バケット名 | |
| `APP_FILES_TABLE` | `files` テーブル名 | |
| `APP_EVENTS_TABLE` | `events` テーブル名 | |
| `APP_NOTIFY_TOPIC_ARN` | 通知用 SNS トピック | |
| `APP_PUBLIC_BASE_URL` | 共有リンクの基点 URL | |
| `APP_MAX_FILE_BYTES` | 最大ファイルサイズ | 104857600 |
| `APP_MAX_EXPIRES_SECONDS` | 最長の有効期限 | 604800 |
| `APP_PRESIGN_PUT_TTL` | アップロード URL の有効秒数 | 900 |
| `APP_PRESIGN_GET_TTL` | ダウンロード URL の有効秒数 | 60 |
| `APP_IP_HASH_SALT` | IP ハッシュ用のソルト(秘密) | ローカルは固定値、AWS では `random_password` で生成(tfstate に入る。state を共有する場合は暗号化したバックエンドを使う) |
| `APP_CLIENT_IP_HEADER` | 信頼できるプロキシが付ける、閲覧者の `ip:port` のヘッダー名。AWS では `CloudFront-Viewer-Address` | 未設定(接続元アドレスを使う) |
| `APP_MAIL_FROM` | `mailer` の送信元アドレス(`mailer` Lambda のみ) | |

### Terraform の分割(目安)

- `modules/storage`: S3、DynamoDB
- `modules/api`: Lambda `api`、API Gateway HTTP API(Q2 は確定。スパイク S9)、IAM
- `modules/workers`: Lambda `cleanup` / `finalize`、Scheduler、SQS
- `modules/notify`: SNS トピック、`mailer` Lambda と購読、送信権限。SES のアイデンティティは環境側で作る(`envs/local` は `terraform_data` で Floci に作成、`envs/aws` は `aws_sesv2_email_identity`)
- `modules/web`: フロントの配信(S3 + OAC + CloudFront)。`/api/*` は API Gateway に転送し、SPA と API を 1 つのドメインで配信する(フロントは相対パスのまま)。パスが静的ファイルでなければ `index.html` を返す CloudFront Function を、web 側の動作だけに付ける(管理リンクは `/m/{id}.{secret}` でドットを含む)
- `envs/aws`: 上記モジュールに加え、ACM(us-east-1)、Route 53、SES のドメイン識別子(DKIM)を作る。`terraform apply` のあと `scripts/deploy-web.sh`(`make aws-web`)で SPA を配信する

### AWS へのデプロイ手順

1. `make aws-plan DOMAIN_NAME=... HOSTED_ZONE_ID=...`(Lambda をビルドして `plan`。`architecture` は `ARCH` で合わせる)
2. `make aws-apply DOMAIN_NAME=... HOSTED_ZONE_ID=...`(確認あり。証明書の検証と CloudFront の作成に十数分かかる)
3. `make aws-web`(`scripts/deploy-web.sh`。SPA の公開)

2 と 3 は `make deploy` でまとめて実行できる。削除は `make aws-destroy CONFIRM=yes`
4. SES はサンドボックスで始まる。検証済みの宛先にしか送れないので、通知を任意の宛先に送るには本番アクセスを申請する

### 実 AWS で未検証の点(初回のデプロイで確認し、結果をここに記録する)

- CloudFront の起点リクエストポリシーが `Authorization` と `CloudFront-Viewer-Address` を API Gateway に渡すこと(渡らない場合は管理 API が `401`、履歴の IP ハッシュが CloudFront のアドレスになる)
- presigned PUT で署名済み `Content-Length` が強制されること(S4。Floci では強制されない)
- SES ドメイン識別子の検証と DKIM、サンドボックスの解除
- argon2id のメモリ(Lambda 512 MB)と実行時間

## 6. 観測性

- ログは JSON の構造化ログ(`level`、`msg`、`request_id`、`file_id`、`event`)。管理トークンやパスワードは出力しない。
- 重要なイベント: `upload_created`、`upload_completed`、`download_issued`、`password_failed`、`file_deleted`(理由付き)。
- メトリクス(AWS のみ): Lambda のエラー数、`cleanup` の削除件数。

## 7. テスト戦略

| 層 | 内容 | 実行場所 |
|---|---|---|
| ユニット | ドメインロジック(期限計算、状態遷移、バリデーション、トークン処理)。AWS SDK はインターフェースで差し替え | ローカル、CI |
| 統合 | Floci に対して、DynamoDB の条件付き更新、S3 の presign と Head と Delete、`cleanup` の動作を検証 | CI(Floci を `docker compose` で起動。Docker ソケットが要るためサービスコンテナは不可)。`go test -tags integration ./internal/store/...` と `scripts/smoke.sh` |
| 並行性 | 回数制限 N のファイルに対し、M 個の並列リクエストでダウンロードを発行し、成功が N 件ちょうどであることを確認 | 統合テストに含める |
| E2E | ブラウザでアップロード → ダウンロード → 期限切れの一連を確認(Playwright、Phase 4) | ローカル、CI |

## 8. 設計判断の記録

- なぜアカウントなしか: 認証基盤への依存を避け、受信者に登録を求めないため(D1)。
- なぜ DynamoDB か: アクセスパターンが少なく、条件付き更新で同時実行制御ができるため(D5)。
- なぜ presigned URL か: ファイルを Lambda に通すと、サイズ制限、課金、タイムアウトの問題が出るため。
- なぜ `complete` API で確定するか: S3 イベントに依存せず、Floci でも確実に動かすため(D11)。
- なぜ GSI で掃除するか: Scan を避けるため。単一パーティション(`SWEEP`)は小規模前提の割り切り。規模が大きくなったら、パーティションをシャーディングする。
