// Package mail は、ダウンロード通知をメールにする(FR-7、Q3)。
package mail

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sesv2/types"
)

// Message は、1 通のメール。
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender は、メールを送信する。
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// SES は、Amazon SES(API v2)経由で送信する。ローカルでは Floci が同じ API を実装している。
type SES struct {
	client *sesv2.Client
	from   string
}

func NewSES(client *sesv2.Client, from string) *SES { return &SES{client: client, from: from} }

var _ Sender = (*SES)(nil)

func (s *SES) Send(ctx context.Context, m Message) error {
	_, err := s.client.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress: aws.String(s.from),
		Destination:      &types.Destination{ToAddresses: []string{m.To}},
		Content: &types.EmailContent{Simple: &types.Message{
			Subject: &types.Content{Data: aws.String(m.Subject), Charset: aws.String("UTF-8")},
			Body:    &types.Body{Text: &types.Content{Data: aws.String(m.Body), Charset: aws.String("UTF-8")}},
		}},
	})
	return err
}

// Download は、ファイルの送信者向けのダウンロードイベントを表す。
type Download struct {
	Target        string
	Filename      string
	DownloadCount int64
	MaxDownloads  *int64
	At            string // RFC 3339
}

// DownloadMessage は、通知メールを組み立てる(上に日本語、下に英語)。
func DownloadMessage(d Download) Message {
	name := clean(d.Filename)
	count := fmt.Sprintf("%d", d.DownloadCount)
	if d.MaxDownloads != nil {
		count = fmt.Sprintf("%d / %d", d.DownloadCount, *d.MaxDownloads)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "あなたが共有したファイル「%s」がダウンロードされました。\n\n", name)
	fmt.Fprintf(&b, "日時: %s\nダウンロード回数: %s\n\n", d.At, count)
	b.WriteString("このメールは、アップロード時に通知先として指定されたため送信しました。\n\n--\n\n")
	fmt.Fprintf(&b, "Your shared file \"%s\" was downloaded.\n\n", name)
	fmt.Fprintf(&b, "Time: %s\nDownloads: %s\n", d.At, count)
	return Message{
		To:      d.Target,
		Subject: fmt.Sprintf("[okuru] ファイル「%s」がダウンロードされました / File downloaded", truncate(name, 60)),
		Body:    b.String(),
	}
}

// clean は制御文字を取り除き、ファイル名からヘッダーや行を注入されないようにする。
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
