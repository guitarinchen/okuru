// Command api は、okuru の HTTP API を動かす。API Gateway(HTTP API、payload 2.0)配下の
// AWS Lambda として、または Lambda 外ではローカルの素の HTTP サーバーとして動作する。
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"okuru/backend/internal/app"
	"okuru/backend/internal/handler"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	h, err := build(context.Background(), log)
	if err != nil {
		log.Error("startup failed", "error", err.Error())
		os.Exit(1)
	}

	if os.Getenv("AWS_LAMBDA_RUNTIME_API") != "" {
		lambda.Start(httpadapter.NewV2(h).ProxyWithContext)
		return
	}
	addr := envStr("APP_LISTEN_ADDR", ":8080")
	log.Info("listening", "addr", addr)
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		log.Error("server stopped", "error", err.Error())
		os.Exit(1)
	}
}

func build(ctx context.Context, log *slog.Logger) (http.Handler, error) {
	svc, err := app.NewService(ctx, log,
		"APP_FILES_TABLE", "APP_FILES_BUCKET", "APP_EVENTS_TABLE", "APP_IP_HASH_SALT")
	if err != nil {
		return nil, err
	}

	var origins []string
	for _, o := range strings.Split(os.Getenv("APP_CORS_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	return handler.New(svc, log, handler.Options{
		AllowedOrigins: origins,
		ClientIPHeader: os.Getenv("APP_CLIENT_IP_HEADER"),
	}), nil
}

func envStr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
