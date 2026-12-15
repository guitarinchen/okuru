# ロードマップ

完了したら `[x]` に更新する。各フェーズには「完了条件」を置く。期間は目安であり、1 人で週末と平日の夜に進める想定。

## Phase 0: 準備とスパイク(目安 2〜3 日)

- [ ] リポジトリを初期化する(`.gitignore`、`LICENSE`、`.editorconfig`)
- [ ] `docs/` と `CLAUDE.md` をリポジトリに配置する
- [x] `docs/floci-spike.md` を実施し、結果を記録する
- [x] 結果をもとに、`CLAUDE.md` の未決事項(Q2、Q3 など)と `docs/architecture.md` を更新する

完了条件: 必須項目(S1〜S9)の合否とフォールバックが記録されている。

## Phase 1: 最短経路(目安 1 週間)

アップロードして、リンクからダウンロードできるところまで。

- [x] Terraform(`envs/local`): S3、DynamoDB(`files` / `events`)、IAM、Lambda `api`、HTTP の入口
- [x] Go のプロジェクトを作る(`backend/`)。ドメイン層とストア層をインターフェースで分ける
- [x] `POST /api/uploads`、`POST /api/uploads/{id}/complete`
- [x] `GET /api/files/{id}`、`POST /api/files/{id}/download`
- [x] 構造化ログとリクエスト ID
- [x] Svelte の最小 UI(アップロード画面、ダウンロード画面)。ブラウザから S3 へ直接 PUT
- [x] ドメイン層のユニットテスト

完了条件: ローカルの Floci 上で、ブラウザからアップロードし、発行されたリンクでダウンロードできる。

## Phase 2: 制御機能(目安 1〜2 週間)

- [x] 有効期限の指定と判定(期限切れは `410`)
- [x] 最大ダウンロード回数の指定と、条件付き更新による原子的な消費
- [x] 並行性テスト(回数 N に対し M 並列で、成功がちょうど N 件)
- [x] パスワード(argon2id)、失敗回数の記録、ロック
- [x] パスワード付きファイルの情報秘匿(検証前はファイル名・サイズを返さない)
- [x] 管理トークン、`GET /api/files/{id}/manage`、`DELETE /api/files/{id}`
- [x] 管理画面(状態、履歴、即時削除)
- [x] ダウンロード通知(`notify` のインターフェース。ローカルはログ出力、AWS は SNS + SES)(SES によるメール送信は Phase 4。現状はログ出力と SNS 発行まで)
- [x] 入力検証とエラー形式の統一(`docs/api.md`)

完了条件: 要件 FR-1 〜 FR-7、FR-9 を満たし、並行性テストが通る。

## Phase 3: 削除、非同期処理、CI(目安 1 週間)

- [x] `cleanup` Lambda と Scheduler(GSI で期限切れ、回数超過、放棄された pending を削除)
- [x] S3 Lifecycle ルールと DynamoDB TTL(バックストップ)
- [x] S3 イベント → SQS → `finalize` Lambda(SHA-256 の記録)
- [ ] GitHub Actions: lint、ユニットテスト、Floci を使った統合テスト、`terraform validate`
- [x] 統合テスト: `cleanup` の動作、条件付き更新、presign

完了条件: FR-8 を満たし、CI が PR ごとに緑になる。

## Phase 4: 仕上げと公開(目安 1〜2 週間)

- [x] UI の改善(進捗表示、エラー表示、レスポンシブ、日本語と英語)
- [x] E2E テスト(Playwright)。`web/e2e/` に 6 件(アップロード→ダウンロード→削除、パスワードとロック、言語切替、入力検証、スマホ幅)。ローカルでは通過、CI は未実行
- [ ] `envs/aws` を整備して、本物の AWS にデプロイ(CloudFront、独自ドメイン、SES の設定)。`envs/aws` と `modules/web` は作成済みで `validate` まで確認。実 AWS での `apply` と、`docs/architecture.md` の「実 AWS で未検証の点」の確認が残り
- [ ] 公開版を小さく運用する(Q7)。自分の仕事で使い、不具合や改善点を記録する
- [x] README を整える(英語と日本語、構成図、デモ GIF、クイックスタート、設計判断)。すべて作成済み(デモ GIF は `npm run demo` で生成)。`scripts/up.sh` を追加した
- [ ] 運用で学んだことをまとめる(問題、原因、対処)

完了条件: README の手順だけで、第三者がローカルで動かせる。公開版が稼働している。

## Phase 5: 拡張(任意)

優先度の高い順:

- [ ] E2E 暗号化(WebCrypto、AES-GCM、鍵は URL の fragment)
- [ ] CLI(Rust または Go)
- [ ] マルチパートアップロード(大容量)
- [ ] ウイルススキャン(ClamAV、`finalize` に統合)
- [ ] アカウント(Cognito)と送信履歴

## ポートフォリオとして見せるためのチェックリスト

- [x] README に構成図(Mermaid)と、動作 GIF がある
- [ ] 「2 コマンドでローカルに立ち上がる」と明記され、実際にその手順で動く
- [ ] CI のバッジがあり、Floci を使った統合テストが回っている
- [ ] 設計判断(なぜこの構成か、何を捨てたか)が文書化されている
- [ ] 同時実行制御、パスワードのロック、期限掃除の設計を説明できる
- [ ] 実際に運用して得た知見(障害や改善)を書いている
- [ ] 同じ Terraform で、ローカルと本物の AWS に、設定の切替だけでデプロイできる
