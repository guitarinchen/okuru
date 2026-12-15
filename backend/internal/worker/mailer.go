package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/mail"

	"github.com/aws/aws-lambda-go/events"

	okmail "okuru/backend/internal/mail"
	"okuru/backend/internal/notify"
)

// Mailer は、ダウンロード通知を運ぶ SNS トピック用のハンドラーを返す。
// 不正なメッセージは(成功し得ないので)破棄し、送信の失敗はエラーとして返して
// Lambda の非同期リトライに再実行させる。
func Mailer(sender okmail.Sender, log *slog.Logger) func(ctx context.Context, ev events.SNSEvent) error {
	return func(ctx context.Context, ev events.SNSEvent) error {
		for _, rec := range ev.Records {
			var msg notify.Message
			if err := json.Unmarshal([]byte(rec.SNS.Message), &msg); err != nil {
				log.Warn("ignoring unparsable notification", "message_id", rec.SNS.MessageID, "error", err.Error())
				continue
			}
			if msg.Type != "download" {
				continue
			}
			addr, err := mail.ParseAddress(msg.Target)
			if err != nil || addr.Name != "" || addr.Address != msg.Target {
				log.Warn("ignoring notification with an invalid target", "file_id", msg.FileID)
				continue
			}
			m := okmail.DownloadMessage(okmail.Download{
				Target: msg.Target, Filename: msg.Filename, DownloadCount: msg.DownloadCount,
				MaxDownloads: msg.MaxDownloads, At: msg.At,
			})
			if err := sender.Send(ctx, m); err != nil {
				log.Error("sending e-mail failed", "file_id", msg.FileID, "error", err.Error())
				return err
			}
			log.Info("notification e-mail sent", "file_id", msg.FileID)
		}
		return nil
	}
}
