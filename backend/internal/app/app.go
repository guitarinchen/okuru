// Package app は、本番の依存(DynamoDB、S3、SNS)を組み立てて domain.Service を作る。
// api、cleanup、finalize の各コマンドで共有する。
package app

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	"okuru/backend/internal/domain"
	"okuru/backend/internal/notify"
	"okuru/backend/internal/password"
	"okuru/backend/internal/store"
)

// NewService は、APP_* 環境変数からサービスを組み立てる。
// 必須の変数が欠けている場合は終了せずエラーとして返し、
// 報告の仕方は各コマンドに任せる。
func NewService(ctx context.Context, log *slog.Logger, required ...string) (*domain.Service, error) {
	for _, name := range required {
		if os.Getenv(name) == "" {
			return nil, &MissingEnvError{Name: name}
		}
	}
	// AWS_ENDPOINT_URL(Lambda 上では Floci が注入する)は、既定の設定が読み取る。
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
	cfg.IPHashSalt = os.Getenv("APP_IP_HASH_SALT")

	// トピック ARN があれば通知を SNS に送り、なければログ出力のみとする(ローカルの既定)。
	var notifier domain.Notifier = notify.Log{Logger: log}
	if arn := os.Getenv("APP_NOTIFY_TOPIC_ARN"); arn != "" {
		notifier = notify.NewSNS(sns.NewFromConfig(awsCfg), arn)
	}

	return domain.NewService(cfg, domain.Deps{
		Files:    store.NewFiles(ddb, os.Getenv("APP_FILES_TABLE")),
		Objects:  store.NewObjects(s3c, os.Getenv("APP_FILES_BUCKET")),
		Events:   store.NewEvents(ddb, os.Getenv("APP_EVENTS_TABLE")),
		Notifier: notifier,
		Hasher:   password.New(),
	}, domain.WithLogger(log)), nil
}

// MissingEnvError は、必須の環境変数が未設定であることを表す。
type MissingEnvError struct{ Name string }

func (e *MissingEnvError) Error() string { return "missing required environment variable " + e.Name }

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
