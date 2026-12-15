# okuru

有効期限・ダウンロード回数・パスワードを指定できる、セルフホスト可能なファイル受け渡しサービスです。

> ステータス: 設計完了、実装はこれから。詳細は [docs/roadmap.md](docs/roadmap.md) を参照。

## 特徴(予定)

- アカウント不要でファイルをアップロードし、共有リンクを発行
- 有効期限(1 時間〜7 日)、最大ダウンロード回数、パスワードを指定可能
- ダウンロード時に送信者へ通知
- 期限切れ・回数超過のファイルは自動削除
- AWS アカウントなしで、[Floci](https://github.com/floci-io/floci)(ローカル AWS エミュレータ)上で全機能が動く
- 同じ Terraform で本物の AWS にもデプロイ可能

## クイックスタート(目標)

```sh
docker compose up -d                       # Floci を起動
cd infra/terraform/envs/local
terraform init && terraform apply          # ローカル AWS にリソースを作成
cd ../../../../web && npm install && npm run dev
```

実装が進んだら、実際に動くコマンドに更新します。

## ドキュメント

- [要件](docs/requirements.md)
- [アーキテクチャ](docs/architecture.md)
- [データモデル](docs/data-model.md)
- [API 仕様](docs/api.md)
- [Floci 事前検証](docs/floci-spike.md)
- [ロードマップ](docs/roadmap.md)
