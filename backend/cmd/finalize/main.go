// Command finalize は、アップロードされたオブジェクトの SHA-256 を記録する。
// SQS 経由で S3 の ObjectCreated イベントを受け取る(docs/architecture.md §3.4)。
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/lambda"

	"okuru/backend/internal/app"
	"okuru/backend/internal/worker"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	svc, err := app.NewService(context.Background(), log, "APP_FILES_TABLE", "APP_FILES_BUCKET", "APP_EVENTS_TABLE")
	if err != nil {
		log.Error("startup failed", "error", err.Error())
		os.Exit(1)
	}
	lambda.Start(worker.Finalize(svc, log))
}
