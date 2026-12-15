// Command api は、okuru の HTTP API を動かす。API Gateway(HTTP API、payload 2.0)配下の
// AWS Lambda として、または Lambda 外ではローカルの素の HTTP サーバーとして動作する。
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"okuru/backend/internal/domain"
	"okuru/backend/internal/handler"
	"okuru/backend/internal/notify"
	"okuru/backend/internal/password"
	"okuru/backend/internal/store"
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
	// AWS_ENDPOINT_URL (injected by Floci on Lambda) is honoured by the default config.
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	local := os.Getenv("AWS_ENDPOINT_URL") != ""

	ddb := dynamodb.NewFromConfig(awsCfg)
	s3c := s3.NewFromConfig(awsCfg, func(o *s3.Options) { o.UsePathStyle = local })

	cfg := domain.DefaultConfig()
	cfg.MaxFileBytes = envInt("APP_MAX_FILE_BYTES", cfg.MaxFileBytes)
	cfg.MaxExpiresIn = envInt("APP_MAX_EXPIRES_SECONDS", cfg.MaxExpiresIn)
	cfg.PutTTL = time.Duration(envInt("APP_PRESIGN_PUT_TTL", int64(cfg.PutTTL/time.Second))) * time.Second
	cfg.GetTTL = time.Duration(envInt("APP_PRESIGN_GET_TTL", int64(cfg.GetTTL/time.Second))) * time.Second
	cfg.PublicBaseURL = strings.TrimRight(envStr("APP_PUBLIC_BASE_URL", "http://localhost:5173"), "/")
	cfg.IPHashSalt = mustEnv("APP_IP_HASH_SALT")

	// With a topic ARN notifications go to SNS; otherwise they are only logged (local default).
	var notifier domain.Notifier = notify.Log{Logger: log}
	if arn := os.Getenv("APP_NOTIFY_TOPIC_ARN"); arn != "" {
		notifier = notify.NewSNS(sns.NewFromConfig(awsCfg), arn)
	}

	svc := domain.NewService(cfg, domain.Deps{
		Files:    store.NewFiles(ddb, mustEnv("APP_FILES_TABLE")),
		Objects:  store.NewObjects(s3c, mustEnv("APP_FILES_BUCKET")),
		Events:   store.NewEvents(ddb, mustEnv("APP_EVENTS_TABLE")),
		Notifier: notifier,
		Hasher:   password.New(),
	}, domain.WithLogger(log))

	var origins []string
	for _, o := range strings.Split(os.Getenv("APP_CORS_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	return handler.New(svc, log, handler.Options{AllowedOrigins: origins}), nil
}

func mustEnv(name string) string {
	v := os.Getenv(name)
	if v == "" {
		slog.Error("missing required environment variable", "name", name)
		os.Exit(1)
	}
	return v
}

func envStr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envInt(name string, def int64) int64 {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		slog.Error("invalid integer environment variable", "name", name, "value", v)
		os.Exit(1)
	}
	return n
}
