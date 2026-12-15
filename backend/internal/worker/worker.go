// Package worker は、非同期ワーカー(cleanup、finalize)の Lambda ハンドラーを持つ。
// 小さなインターフェース越しの素の関数なので、AWS なしでテストできる。
package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/aws/aws-lambda-go/events"

	"okuru/backend/internal/domain"
)

// Sweeper は、domain.Service のうち cleanup が必要とする部分。
type Sweeper interface {
	Sweep(ctx context.Context, limit int) (domain.SweepResult, error)
}

// Finalizer は、domain.Service のうち finalize が必要とする部分。
type Finalizer interface {
	Finalize(ctx context.Context, key string) error
}

const (
	sweepBatch = 100
	// maxBatches は 1 回の実行の上限(約 1000 ファイル)。残りは次回の定期実行が続きを処理する。
	maxBatches = 10
)

// Cleanup は、EventBridge Scheduler から呼ばれるハンドラーを返す。ペイロードは無視する。
func Cleanup(s Sweeper, log *slog.Logger) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		var total domain.SweepResult
		for i := 0; i < maxBatches; i++ {
			res, err := s.Sweep(ctx, sweepBatch)
			total.Scanned += res.Scanned
			total.Deleted += res.Deleted
			total.Failed += res.Failed
			if err != nil {
				log.Error("cleanup failed", "error", err.Error(), "deleted", total.Deleted)
				return err
			}
			// インデックスを使い切ったとき、または何も削除できなかったときは止める(次回の実行で再試行)。
			if res.Scanned < sweepBatch || res.Deleted == 0 {
				break
			}
		}
		log.Info("cleanup finished", "scanned", total.Scanned, "deleted", total.Deleted, "failed", total.Failed)
		if total.Failed > 0 {
			return fmt.Errorf("cleanup: %d of %d files failed", total.Failed, total.Scanned)
		}
		return nil
	}
}

// s3Notification は、S3 イベント通知のうち finalize が読む部分。
type s3Notification struct {
	Records []struct {
		S3 struct {
			Object struct {
				Key string `json:"key"`
			} `json:"object"`
		} `json:"s3"`
	} `json:"Records"`
}

// Finalize は、S3 の ObjectCreated イベントを受け取る SQS キュー用のハンドラーを返す。
// エラーを返すと SQS がバッチを再配信するが、Finalize は冪等なので安全。
func Finalize(f Finalizer, log *slog.Logger) func(ctx context.Context, ev events.SQSEvent) error {
	return func(ctx context.Context, ev events.SQSEvent) error {
		for _, msg := range ev.Records {
			keys, err := ObjectKeys(msg.Body)
			if err != nil {
				// 不正なメッセージは成功し得ないので、無限ループにせず破棄する。
				log.Warn("ignoring unparsable message", "message_id", msg.MessageId, "error", err.Error())
				continue
			}
			for _, key := range keys {
				if err := f.Finalize(ctx, key); err != nil {
					log.Error("finalize failed", "key", key, "error", err.Error())
					return err
				}
				log.Info("finalized", "key", key)
			}
		}
		return nil
	}
}

// ObjectKeys は、S3 通知からオブジェクトキーを取り出す。通知の設定時に S3 が送る
// s3:TestEvent には Records がないので、キーは返らない。
func ObjectKeys(body string) ([]string, error) {
	var n s3Notification
	if err := json.Unmarshal([]byte(body), &n); err != nil {
		return nil, err
	}
	var keys []string
	for _, r := range n.Records {
		// S3 は通知内のキーを URL エンコードする(空白は "+" になる)。
		k, err := url.QueryUnescape(r.S3.Object.Key)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, nil
}
