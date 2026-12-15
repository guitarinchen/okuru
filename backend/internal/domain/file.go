package domain

import "context"

// Status は、ファイルのライフサイクル状態である(docs/data-model.md)。
type Status string

const (
	StatusPending Status = "pending"
	StatusActive  Status = "active"
	StatusDeleted Status = "deleted"
)

// File is the metadata of a shared file. Times are UTC epoch seconds.
type File struct {
	FileID             string
	Status             Status
	S3Key              string
	Filename           string
	ContentType        string
	Size               int64
	Encrypted          bool
	RequestedExpiresIn int64
	ExpiresAt          int64
	MaxDownloads       *int64 // nil means unlimited
	DownloadCount      int64
	ManageSecretHash   string
	CreatedAt          int64
}

// Expired reports whether the file's deadline has passed at now.
func (f *File) Expired(now int64) bool { return f.ExpiresAt <= now }

// Exhausted は、許可されたダウンロード回数をすべて発行済みかを返す。
func (f *File) Exhausted() bool {
	return f.MaxDownloads != nil && f.DownloadCount >= *f.MaxDownloads
}

// FileStore persists file metadata. Implementations must make Activate and
// ConsumeDownload atomic (conditional writes).
type FileStore interface {
	// Create inserts a new file; it fails if the ID already exists.
	Create(ctx context.Context, f *File) error
	// Get は、ファイルが存在しなければ ErrNotFound を返す。
	Get(ctx context.Context, id string) (*File, error)
	// Activate moves pending -> active and sets the new deadline.
	// It returns ErrConditionFailed unless status is pending and expires_at > now.
	Activate(ctx context.Context, id string, expiresAt, now int64) error
	// ConsumeDownload atomically increments download_count. It returns
	// ErrConditionFailed unless the file is active, not expired and not exhausted.
	// The returned file reflects the updated values.
	ConsumeDownload(ctx context.Context, id string, now int64) (*File, error)
	// ShortenExpiry lowers expires_at to soon if it is currently later (best effort).
	ShortenExpiry(ctx context.Context, id string, soon int64) error
}
