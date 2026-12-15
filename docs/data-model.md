# データモデル(DynamoDB)

課金モードは `PAY_PER_REQUEST`。時刻はすべて UTC の epoch 秒(Number)で保存する。

## 1. テーブル `files`

| 属性 | 型 | 内容 |
|---|---|---|
| `file_id`(PK) | S | 共有 ID。128 bit の乱数を base64url で表現(22 文字) |
| `status` | S | `pending` / `active` / `deleted` |
| `s3_key` | S | `files/{file_id}`(元のファイル名は含めない。決定 D8) |
| `filename` | S | 元のファイル名 |
| `content_type` | S | MIME タイプ |
| `size` | N | バイト数(宣言値。`complete` で検証) |
| `sha256` | S | Phase 3 で記録(任意) |
| `encrypted` | BOOL | E2E 暗号化の有無(MVP では常に false。決定 D9) |
| `requested_expires_in` | N | 指定された有効期間(秒) |
| `expires_at` | N | 期限。pending のときは「アップロード猶予」(作成から 1 時間)、`complete` 後は「確定時刻 + requested_expires_in」 |
| `max_downloads` | N | 最大ダウンロード回数。無制限なら属性自体を持たない |
| `download_count` | N | 発行済みダウンロード回数(初期値 0) |
| `password_hash` | S | argon2id。パスワードなしなら持たない |
| `failed_attempts` | N | パスワード失敗の連続回数 |
| `locked_until` | N | ロック解除時刻。ロックされていなければ持たない |
| `manage_secret_hash` | S | 管理トークンの秘密部分の SHA-256(hex) |
| `notify_target` | S | 通知先(メールアドレス)。任意 |
| `created_at` | N | 作成時刻 |
| `deleted_at` | N | 削除時刻 |
| `deleted_reason` | S | `expired` / `exhausted` / `revoked` / `abandoned` |
| `gsi1pk` | S | 掃除用。削除されていない間は `SWEEP`。削除時に属性ごと外す(スパースインデックス) |
| `gsi1sk` | N | 掃除用。`expires_at` と同じ値を持つ(`expires_at` を更新するときに同時に更新する) |
| `ttl` | N | DynamoDB TTL 用。削除済みの墓標を、削除の 1 日後に消す |

### GSI1(掃除用)

- パーティションキー: `gsi1pk`、ソートキー: `gsi1sk`
- 射影: `KEYS_ONLY` + `s3_key`、`status`
- 用途: `gsi1pk = SWEEP AND gsi1sk <= :now` で、期限が来たファイルを取得する

## 2. テーブル `events`

| 属性 | 型 | 内容 |
|---|---|---|
| `file_id`(PK) | S | 対象ファイル |
| `sk`(SK) | S | `{epoch ミリ秒をゼロ埋め}#{ULID}`(時系列で並ぶ) |
| `type` | S | `created` / `completed` / `download_issued` / `password_failed` / `revoked` / `deleted` |
| `ip_hash` | S | ソルト付き SHA-256 の先頭 16 文字(生の IP は保存しない) |
| `user_agent` | S | 先頭 200 文字まで |
| `detail` | M | 補足(削除理由など) |
| `ttl` | N | 対象ファイルの期限 + 30 日 |

## 3. アクセスパターン

| ID | 操作 | 実装 |
|---|---|---|
| AP1 | ファイルを ID で取得 | `GetItem files[file_id]` |
| AP2 | アップロードを作成 | `PutItem files`(条件: `attribute_not_exists(file_id)`) |
| AP3 | アップロードを確定 | `UpdateItem`(条件: `status = pending` かつ `expires_at > now`)。`status = active` にし、`expires_at` と `gsi1sk` を更新 |
| AP4 | ダウンロードを消費 | `UpdateItem`(下記の条件式) |
| AP5 | パスワード失敗を記録 | `UpdateItem`(`failed_attempts` を加算。上限に達したら `locked_until` を設定) |
| AP6 | 掃除対象の取得 | `Query files.GSI1`(`gsi1pk = SWEEP AND gsi1sk <= now`) |
| AP7 | 削除を記録 | `UpdateItem`(`status = deleted`、`REMOVE gsi1pk, gsi1sk`、`ttl` 設定) |
| AP8 | ファイルの履歴を取得 | `Query events`(`file_id` で、`sk` の降順) |

## 4. 条件式

### AP4 ダウンロードの消費(原子的)

```
UpdateItem files[file_id]
  UpdateExpression:    ADD download_count :one
  ConditionExpression: #status = :active
                       AND expires_at > :now
                       AND (attribute_not_exists(max_downloads) OR download_count < max_downloads)
                       AND (attribute_not_exists(locked_until) OR locked_until <= :now)
  ReturnValues:        ALL_NEW
```

- `download_count < max_downloads` のように、属性同士の比較が条件式で書ける。これで「無制限」と「回数制限あり」を 1 つの式で扱える。
- 条件に失敗した場合(`ConditionalCheckFailedException`)は、再度 `GetItem` して理由(期限切れ、回数超過、ロック)を判定し、`410` や `429` を返す。
- 更新後の値(`ALL_NEW`)で `download_count >= max_downloads` なら、続けて次を実行する(ベストエフォート)。
  `SET expires_at = :soon, gsi1sk = :soon`(`:soon = now + 120`。条件: `expires_at > :soon`)
- パスワード検証は、この更新の前に行う。検証に失敗した場合は、回数を消費しない。

### AP5 パスワード失敗

```
UpdateItem files[file_id]
  UpdateExpression: ADD failed_attempts :one
  ReturnValues:     ALL_NEW
```

- 更新後の `failed_attempts >= 5` なら、続けて `SET locked_until = :now + 900, failed_attempts = :zero` を実行する。
- 検証に成功したら、`failed_attempts` を 0 に戻す(`REMOVE locked_until` も同時に)。

### AP3 アップロードの確定

```
UpdateItem files[file_id]
  UpdateExpression:    SET #status = :active, expires_at = :exp, gsi1sk = :exp
  ConditionExpression: #status = :pending AND expires_at > :now
```

`complete` が二重に呼ばれても、2 回目は条件で失敗する(冪等に扱い、すでに active なら 200 を返す)。

## 5. 項目の例

```json
{
  "file_id": "q3F9xK1mZ0b7Yw2LhVt8cA",
  "status": "active",
  "s3_key": "files/q3F9xK1mZ0b7Yw2LhVt8cA",
  "filename": "請求書_2026-12.pdf",
  "content_type": "application/pdf",
  "size": 482113,
  "encrypted": false,
  "requested_expires_in": 86400,
  "expires_at": 1797400000,
  "max_downloads": 3,
  "download_count": 1,
  "password_hash": "$argon2id$v=19$m=65536,t=3,p=2$...",
  "manage_secret_hash": "<sha256-hex>",
  "notify_target": "me@example.com",
  "created_at": 1797313600,
  "gsi1pk": "SWEEP",
  "gsi1sk": 1797400000
}
```

## 6. Terraform での定義の要点

- `files`: ハッシュキー `file_id`、GSI1(`gsi1pk` / `gsi1sk`)、TTL 属性 `ttl`
- `events`: ハッシュキー `file_id`、レンジキー `sk`、TTL 属性 `ttl`
- Floci で TTL や GSI の挙動が異なる場合は `docs/floci-spike.md` に記録する(TTL に依存しない設計にしてあるので、機能には影響しない)
