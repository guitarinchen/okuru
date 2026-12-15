// Package notify は、ダウンロード通知を配信する(FR-7、Q3)。
//
// ローカルでは通知をログに書き出す。トピック ARN があれば SNS に発行し、
// AWS ではサブスクライバー(SES ベース、Phase 4)がメールに変換する。
package notify

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"

	"okuru/backend/internal/domain"
)

// Log は、通知をログ出力することで domain.Notifier を実装する。
type Log struct{ Logger *slog.Logger }

var _ domain.Notifier = Log{}

func (l Log) Notify(_ context.Context, n domain.Notification) error {
	l.Logger.Info("download notification", "event", "notification", "file_id", n.FileID,
		"target", n.Target, "download_count", n.DownloadCount)
	return nil
}

// SNS は、JSON メッセージをトピックに発行することで domain.Notifier を実装する。
type SNS struct {
	client   *sns.Client
	topicARN string
}

var _ domain.Notifier = (*SNS)(nil)

func NewSNS(client *sns.Client, topicARN string) *SNS {
	return &SNS{client: client, topicARN: topicARN}
}

// Message は、トピックに発行するペイロード。
type Message struct {
	Type          string `json:"type"`
	FileID        string `json:"fileId"`
	Filename      string `json:"filename"`
	Target        string `json:"target"`
	DownloadCount int64  `json:"downloadCount"`
	MaxDownloads  *int64 `json:"maxDownloads,omitempty"`
	At            string `json:"at"`
}

func (s *SNS) Notify(ctx context.Context, n domain.Notification) error {
	body, err := json.Marshal(Message{
		Type: "download", FileID: n.FileID, Filename: n.Filename, Target: n.Target,
		DownloadCount: n.DownloadCount, MaxDownloads: n.MaxDownloads, At: n.At.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	_, err = s.client.Publish(ctx, &sns.PublishInput{
		TopicArn: aws.String(s.topicARN),
		Message:  aws.String(string(body)),
		// サブスクライバーが本文を解析せずに宛先で絞り込めるようにする。
		MessageAttributes: map[string]snstypes.MessageAttributeValue{
			"target": {DataType: aws.String("String"), StringValue: aws.String(n.Target)},
		},
	})
	return err
}
