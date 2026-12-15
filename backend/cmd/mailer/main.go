// Command mailer は、ダウンロード通知メールを送る。api が発行する SNS トピックを
// サブスクライブしている(docs/architecture.md §2)。
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"okuru/backend/internal/mail"
	"okuru/backend/internal/worker"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	from := os.Getenv("APP_MAIL_FROM")
	if from == "" {
		log.Error("startup failed", "error", "missing required environment variable APP_MAIL_FROM")
		os.Exit(1)
	}
	// AWS_ENDPOINT_URL(Lambda 上では Floci が注入する)は、既定の設定が読み取る。
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Error("startup failed", "error", err.Error())
		os.Exit(1)
	}
	lambda.Start(worker.Mailer(mail.NewSES(sesv2.NewFromConfig(cfg), from), log))
}
