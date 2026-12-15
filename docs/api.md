# HTTP API 仕様

- ベースパス: `/api`
- 形式: JSON(`Content-Type: application/json`)。文字コードは UTF-8
- 時刻: ISO 8601(UTC、例 `2026-12-16T09:00:00Z`)
- 管理操作の認証: `Authorization: Bearer {manageToken}`(管理トークンは `{id}.{secret}` 形式)
- すべてのレスポンスに `Cache-Control: no-store` を付ける

## エラー形式

```json
{ "error": { "code": "expired", "message": "このファイルは有効期限が切れています" } }
```

| HTTP | code | 意味 |
|---|---|---|
| 400 | `invalid_request` | 入力が不正(サイズ超過、期限の範囲外、サイズ不一致など) |
| 401 | `unauthorized` | 管理トークンが不正 |
| 403 | `invalid_password` | パスワードが違う |
| 404 | `not_found` | 存在しない(削除済みを含む) |
| 409 | `invalid_state` | 状態が合わない(例: pending でないものを complete) |
| 410 | `expired` | 有効期限切れ |
| 410 | `exhausted` | ダウンロード回数の上限に到達 |
| 413 | `payload_too_large` | 宣言したサイズが上限を超えている |
| 423 | `locked` | パスワード失敗が続いてロック中(`retryAfter` 秒を含める) |
| 429 | `rate_limited` | API のスロットリング |
| 500 | `internal` | サーバー内部エラー |

## エンドポイント

### POST `/api/uploads`

アップロードを開始する。

リクエスト:

```json
{
  "filename": "report.pdf",
  "size": 482113,
  "contentType": "application/pdf",
  "expiresIn": 86400,
  "maxDownloads": 3,
  "password": "<password>",
  "notifyTarget": "me@example.com"
}
```

- `expiresIn`(秒、60〜604800)、`maxDownloads`(1〜100)、`password`(8〜128 文字)、`notifyTarget` は省略可能。省略時は既定値(24 時間、無制限、なし、なし)
- `maxDownloads` を省略または `null` にすると無制限

レスポンス `201`:

```json
{
  "id": "q3F9xK1mZ0b7Yw2LhVt8cA",
  "shareUrl": "https://example.com/s/q3F9xK1mZ0b7Yw2LhVt8cA",
  "manageToken": "<id>.<secret>",
  "manageUrl": "https://example.com/m/<id>.<secret>",
  "upload": {
    "method": "PUT",
    "url": "https://.../files/q3F9...?X-Amz-Signature=...",
    "headers": { "Content-Type": "application/pdf" },
    "expiresIn": 900
  }
}
```

- `manageToken` はこのレスポンスでしか返さない。
- `upload.headers` は、PUT 時にそのまま付けるヘッダー。`Content-Length` は署名に含まれるが、ブラウザが本文から自動で付けるため、`headers` には含めない(`fetch` や XHR では設定できない)。宣言した `size` と異なるサイズの PUT は、実 AWS では署名の不一致で拒否される。Floci は拒否しないため、`complete` の `HeadObject` によるサイズ検証が必須(スパイク S4)。
- `notifyTarget` はメールアドレスのみ(表示名付きは不可、254 文字以内)。ダウンロードを発行するたびに通知する(ベストエフォート。通知の失敗はダウンロードに影響しない)。
- `password` は 8〜128 文字。サーバーには argon2id のハッシュだけを保存する。
- `size` が上限を超える場合は `413`。

### POST `/api/uploads/{id}/complete`

アップロードの完了を通知し、ファイルを有効化する。認証: 管理トークン。

レスポンス `200`:

```json
{ "id": "q3F9...", "status": "active", "expiresAt": "2026-12-16T09:00:00Z" }
```

- S3 に実体がない、またはサイズが不一致の場合は `400`(実体があれば削除する)。
- すでに active なら `200` を返す(冪等)。
- pending の猶予時間(1 時間)を過ぎていれば `410` `expired`。

### GET `/api/files/{id}`

受信者向けのメタ情報。認証なし。

レスポンス `200`(パスワードなし):

```json
{
  "id": "q3F9...",
  "requiresPassword": false,
  "filename": "report.pdf",
  "size": 482113,
  "expiresAt": "2026-12-16T09:00:00Z"
}
```

- パスワード付きの場合は、`filename` と `size` を含めない(`requiresPassword: true` と `expiresAt` のみ)。
- 状態が active 以外、または期限切れの場合は、`404`(存在しない)または `410`(期限切れ・回数超過)。

### POST `/api/files/{id}/download`

ダウンロード用の短命 URL を発行する。回数を 1 消費する(決定 D6)。

リクエスト:

```json
{ "password": "<password>" }
```

レスポンス `200`:

```json
{
  "url": "https://.../files/q3F9...?X-Amz-Signature=...",
  "filename": "report.pdf",
  "size": 482113,
  "expiresIn": 60
}
```

- リクエストボディは省略できる(パスワードなしのファイル)。パスワードが不要なファイルに `password` を付けても無視する。
- パスワード付きで未指定の場合は `403` `invalid_password`(失敗回数には数えない)。誤ったパスワードも `403` で、ダウンロード回数は消費しない。
- 同じファイルで 5 回失敗すると 15 分間ロックされ、`423` `locked` を返す(5 回目の失敗の応答も `423`)。ロック中は正しいパスワードでも `423` で、回数を消費しない。応答の `error.retryAfter` と `Retry-After` ヘッダーに、解除までの秒数が入る。
- 正しいパスワードで成功すると、失敗回数とロックをリセットする。
- ファイル名とサイズは、パスワードの検証に成功したこの応答で初めて返す。

### GET `/api/files/{id}/manage`

送信者向けの詳細と履歴。認証: 管理トークン。

レスポンス `200`:

```json
{
  "id": "q3F9...",
  "status": "active",
  "filename": "report.pdf",
  "size": 482113,
  "expiresAt": "2026-12-16T09:00:00Z",
  "maxDownloads": 3,
  "downloadCount": 1,
  "requiresPassword": true,
  "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "events": [
    { "type": "download_issued", "at": "2026-12-15T10:11:12Z", "ipHash": "a1b2c3d4e5f60718", "userAgent": "Mozilla/5.0 ..." }
  ]
}
```

- `events` は新しい順で、最大 100 件。`ipHash` はソルト付き SHA-256 の先頭 16 文字(生の IP は保存しない)。`userAgent` は先頭 200 文字まで。どちらも記録がなければ省略する。
- `status` は保存されている状態(`pending` / `active` / `deleted`)。期限切れや回数超過は、`expiresAt`、`downloadCount`、`maxDownloads` から判断する。削除後も、墓標が残る間(1 日)は `deleted` として参照できる。
- `maxDownloads` は無制限のとき省略する。
- `sha256` はアップロード後に非同期で記録する(`finalize`)ため、直後は省略される。`deletedReason` は削除済みのときだけ付き、`revoked` / `expired` / `exhausted` / `abandoned` のいずれか。

### DELETE `/api/files/{id}`

即時に失効させ、S3 のファイルを削除する。認証: 管理トークン。

レスポンス `204`。すでに削除済みなら `204`(冪等)。存在しない ID は `404`。

- S3 のオブジェクトを先に削除し、そのあと DynamoDB を `deleted`(理由 `revoked`)に更新する。途中で失敗しても、再実行で完了する。
- アップロード未完了(`pending`)のファイルも削除できる。

### GET `/api/health`

死活確認。`200 {"status":"ok"}`。

## CORS

- 許可オリジン: `APP_PUBLIC_BASE_URL` のオリジン(ローカルでは Vite の開発サーバーも許可)
- 許可ヘッダー: `Content-Type`、`Authorization`
- S3 バケット側にも、Web オリジンからの `PUT` / `GET` を許可する CORS を設定する(`ETag` を公開)

## レート制限

- API Gateway のスロットリング(例: 平常 10 リクエスト/秒、バースト 20)
- パスワード失敗: ファイル単位で 5 回失敗すると 15 分ロック(アプリ側。`docs/data-model.md` の AP5)
