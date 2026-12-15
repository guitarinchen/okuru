// Command cleanup は、期限切れ・回数超過・放棄されたファイルを削除する。
// EventBridge Scheduler から起動される(docs/architecture.md §3.3)。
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
	h := worker.Cleanup(svc, log)
	if os.Getenv("AWS_LAMBDA_RUNTIME_API") == "" {
		// シェルから 1 回だけ実行する(ローカルでのデバッグ用)。
		if err := h(context.Background()); err != nil {
			os.Exit(1)
		}
		return
	}
	lambda.Start(h)
}
