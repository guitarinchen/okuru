package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// ObjectStore は、ファイル本体のバイト列を保管するストレージ(S3)を抽象化する。
type ObjectStore interface {
	PresignPut(ctx context.Context, key string, size int64, ttl time.Duration) (string, error)
	PresignGet(ctx context.Context, key, filename string, ttl time.Duration) (string, error)
	// Size はオブジェクトのサイズを返す。オブジェクトが存在しなければ found は false。
	Size(ctx context.Context, key string) (size int64, found bool, err error)
	Delete(ctx context.Context, key string) error
	// SHA256 はオブジェクトをストリームで読み、16 進数のダイジェストを返す。
	// 存在しなければ found は false。
	SHA256(ctx context.Context, key string) (sum string, found bool, err error)
}

// PasswordHasher は、パスワードのハッシュ化と検証を行う(本番では argon2id)。
type PasswordHasher interface {
	Hash(password string) (string, error)
	// Verify は、パスワードが誤っていれば false を返す(エラーは返さない)。
	Verify(encoded, password string) (bool, error)
}

// EventType は、履歴エントリの種類である(docs/data-model.md)。
type EventType string

const (
	EventCreated        EventType = "created"
	EventCompleted      EventType = "completed"
	EventDownloadIssued EventType = "download_issued"
	EventPasswordFailed EventType = "password_failed"
	EventRevoked        EventType = "revoked"
	EventDeleted        EventType = "deleted"
)

// Event は、ファイルの履歴の 1 件である。生の IP アドレスは保存しない。
type Event struct {
	FileID    string
	Type      EventType
	At        time.Time
	IPHash    string
	UserAgent string
	Detail    map[string]string
	TTL       int64 // エポック秒。この時刻以降にイベントを削除する
}

// EventStore は、ファイルの履歴を永続化する。
type EventStore interface {
	Put(ctx context.Context, e *Event) error
	// List は、ファイルのイベントを新しい順に最大 limit 件返す。
	List(ctx context.Context, fileID string, limit int) ([]Event, error)
}

// Notification は、送信者にファイルがダウンロードされたことを知らせる。
type Notification struct {
	FileID        string
	Filename      string
	Target        string
	DownloadCount int64
	MaxDownloads  *int64
	At            time.Time
}

// Notifier は、ダウンロード通知を配信する。配信はベストエフォート。
type Notifier interface {
	Notify(ctx context.Context, n Notification) error
}

// RequestMeta は呼び出し元を表す。context に載せて運ぶことで、
// すべてのシグネチャを変えずにユースケースが履歴を記録できる。
type RequestMeta struct {
	IP        string
	UserAgent string
}

type metaKey struct{}

// WithRequestMeta は、呼び出し元のメタデータを載せた context を返す。
func WithRequestMeta(ctx context.Context, m RequestMeta) context.Context {
	return context.WithValue(ctx, metaKey{}, m)
}

func requestMeta(ctx context.Context) RequestMeta {
	m, _ := ctx.Value(metaKey{}).(RequestMeta)
	return m
}

// hashIP は SHA-256(salt + ip) の先頭 16 文字(16 進数)を返す。IP が空なら "" を返す。
func hashIP(salt, ip string) string {
	if ip == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(salt + ip))
	return hex.EncodeToString(sum[:])[:16]
}

type nopEvents struct{}

func (nopEvents) Put(context.Context, *Event) error                  { return nil }
func (nopEvents) List(context.Context, string, int) ([]Event, error) { return nil, nil }

type nopNotifier struct{}

func (nopNotifier) Notify(context.Context, Notification) error { return nil }
