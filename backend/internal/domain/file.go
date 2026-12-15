package domain

import "context"

// Status は、ファイルのライフサイクル状態である(docs/data-model.md)。
type Status string

const (
	StatusPending Status = "pending"
	StatusActive  Status = "active"
	StatusDeleted Status = "deleted"
)

// ファイル削除時に記録する理由。
const (
	ReasonExpired   = "expired"
	ReasonExhausted = "exhausted"
	ReasonRevoked   = "revoked"
	ReasonAbandoned = "abandoned"
)

// File は、共有ファイルのメタデータである。時刻は UTC のエポック秒。
type File struct {
	FileID             string
	Status             Status
	S3Key              string
	Filename           string
	ContentType        string
	Size               int64
	SHA256             string // 16 進数。finalize が非同期に記録する
	Encrypted          bool
	RequestedExpiresIn int64
	ExpiresAt          int64
	MaxDownloads       *int64 // nil は無制限
	DownloadCount      int64
	PasswordHash       string // 空はパスワードなし
	FailedAttempts     int64
	LockedUntil        int64 // 0 はロックなし
	ManageSecretHash   string
	NotifyTarget       string
	CreatedAt          int64
	DeletedAt          int64
	DeletedReason      string
}

// Expired は、now の時点でファイルの期限を過ぎているかを返す。
func (f *File) Expired(now int64) bool { return f.ExpiresAt <= now }

// Exhausted は、許可されたダウンロード回数をすべて発行済みかを返す。
func (f *File) Exhausted() bool {
	return f.MaxDownloads != nil && f.DownloadCount >= *f.MaxDownloads
}

// RequiresPassword は、ダウンロードにパスワードが必要かを返す。
func (f *File) RequiresPassword() bool { return f.PasswordHash != "" }

// Locked は、パスワードの試行が現在ブロックされているかを返す。
func (f *File) Locked(now int64) bool { return f.LockedUntil > now }

// FileStore は、ファイルのメタデータを永続化する。実装は Activate、
// ConsumeDownload、RecordPasswordFailure をアトミック(条件付き書き込み)にすること。
type FileStore interface {
	// Create は新しいファイルを挿入する。ID が既に存在する場合は失敗する。
	Create(ctx context.Context, f *File) error
	// Get は、ファイルが存在しなければ ErrNotFound を返す。
	Get(ctx context.Context, id string) (*File, error)
	// Activate は pending -> active に遷移させ、新しい期限を設定する。
	// status が pending かつ expires_at > now でなければ ErrConditionFailed を返す。
	Activate(ctx context.Context, id string, expiresAt, now int64) error
	// ConsumeDownload は download_count をアトミックに加算する。ファイルが active で、
	// 期限切れ・回数上限到達・ロックのいずれでもない場合を除き ErrConditionFailed を返す。
	// 返すファイルは更新後の値を反映している。
	ConsumeDownload(ctx context.Context, id string, now int64) (*File, error)
	// ShortenExpiry は、expires_at が soon より後なら soon に早める(ベストエフォート)。
	ShortenExpiry(ctx context.Context, id string, soon int64) error
	// RecordPasswordFailure は失敗回数をアトミックに 1 加算する。回数が maxAttempts に
	// 達したら locked_until = now + lockSeconds を設定し、カウンタをリセットする。
	// 新しいカウンタと locked_until(ロックしていなければ 0)を返す。
	RecordPasswordFailure(ctx context.Context, id string, now, maxAttempts, lockSeconds int64) (attempts, lockedUntil int64, err error)
	// ResetPasswordFailures は、パスワードが正しかった後に failed_attempts と locked_until を消去する。
	ResetPasswordFailures(ctx context.Context, id string) error
	// MarkDeleted は status=deleted にし、sweep 用インデックスから外して TTL を設定する。
	// ファイルが既に削除済みなら ErrConditionFailed を返す。
	MarkDeleted(ctx context.Context, id, reason string, now, ttl int64) error
	// ListSweepable は、削除済みでなく expires_at <= now のファイルを最大 limit 件返す(AP6)。
	// 結果は古い可能性があり、MarkDeleted が最終的な防御になる。
	ListSweepable(ctx context.Context, now int64, limit int) ([]*File, error)
	// SetSHA256 は、active または pending のファイルの内容ハッシュを記録する(Phase 3)。
	SetSHA256(ctx context.Context, id, sum string) error
}
