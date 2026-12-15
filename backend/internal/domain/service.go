package domain

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"time"
	"unicode/utf8"
)

// ObjectStore は、ファイル本体のバイト列を保管するストレージ(S3)を抽象化する。
type ObjectStore interface {
	PresignPut(ctx context.Context, key string, size int64, ttl time.Duration) (string, error)
	PresignGet(ctx context.Context, key, filename string, ttl time.Duration) (string, error)
	// Size はオブジェクトのサイズを返す。オブジェクトが存在しなければ found は false。
	Size(ctx context.Context, key string) (size int64, found bool, err error)
	Delete(ctx context.Context, key string) error
}

// Config は、サービスの制限値と設定を保持する(docs/requirements.md §5)。
type Config struct {
	MaxFileBytes     int64
	MinExpiresIn     int64 // 秒
	MaxExpiresIn     int64
	DefaultExpiresIn int64
	MaxMaxDownloads  int64
	PutTTL           time.Duration
	GetTTL           time.Duration
	PendingGrace     time.Duration // how long a pending upload may stay incomplete
	ExhaustedGrace   time.Duration // deadline given to a file once its last download is issued
	PublicBaseURL    string
}

// DefaultConfig returns the documented defaults.
func DefaultConfig() Config {
	return Config{
		MaxFileBytes:     100 * 1024 * 1024,
		MinExpiresIn:     60,
		MaxExpiresIn:     7 * 24 * 3600,
		DefaultExpiresIn: 24 * 3600,
		MaxMaxDownloads:  100,
		PutTTL:           15 * time.Minute,
		GetTTL:           60 * time.Second,
		PendingGrace:     time.Hour,
		ExhaustedGrace:   120 * time.Second,
	}
}

// Service implements the use cases. It depends only on interfaces.
type Service struct {
	cfg     Config
	files   FileStore
	objects ObjectStore
	now     func() time.Time
	rand    io.Reader
	log     *slog.Logger
}

// Option customises a Service (mainly for tests).
type Option func(*Service)

func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }
func WithRand(r io.Reader) Option           { return func(s *Service) { s.rand = r } }
func WithLogger(l *slog.Logger) Option      { return func(s *Service) { s.log = l } }

func NewService(cfg Config, files FileStore, objects ObjectStore, opts ...Option) *Service {
	s := &Service{cfg: cfg, files: files, objects: objects, now: time.Now, rand: rand.Reader, log: slog.Default()}
	for _, o := range opts {
		o(s)
	}
	return s
}

// UploadInput は、アップロード開始のリクエストである。
type UploadInput struct {
	Filename     string
	Size         int64
	ContentType  string
	ExpiresIn    *int64
	MaxDownloads *int64
	Password     string
	NotifyTarget string
}

// PresignedUpload は、クライアントがバイト列を PUT する方法を伝える。
type PresignedUpload struct {
	Method    string
	URL       string
	Headers   map[string]string
	ExpiresIn int64
}

// UploadOutput は CreateUpload が返す。ManageToken が表示されるのはここだけ。
type UploadOutput struct {
	ID          string
	ShareURL    string
	ManageToken string
	ManageURL   string
	Upload      PresignedUpload
}

// CreateUpload は、リクエストを検証し、pending のファイルを保存して PUT URL を署名する。
func (s *Service) CreateUpload(ctx context.Context, in UploadInput) (*UploadOutput, error) {
	if in.Password != "" || in.NotifyTarget != "" {
		return nil, newError(KindInvalidRequest, "password and notifyTarget are not supported yet")
	}
	if err := validateFilename(in.Filename); err != nil {
		return nil, err
	}
	if in.Size <= 0 {
		return nil, newError(KindInvalidRequest, "size must be greater than 0")
	}
	if in.Size > s.cfg.MaxFileBytes {
		return nil, newError(KindPayloadTooLarge, "size exceeds the maximum of "+strconv.FormatInt(s.cfg.MaxFileBytes, 10)+" bytes")
	}
	expiresIn := s.cfg.DefaultExpiresIn
	if in.ExpiresIn != nil {
		expiresIn = *in.ExpiresIn
	}
	if expiresIn < s.cfg.MinExpiresIn || expiresIn > s.cfg.MaxExpiresIn {
		return nil, newError(KindInvalidRequest, "expiresIn must be between "+
			strconv.FormatInt(s.cfg.MinExpiresIn, 10)+" and "+strconv.FormatInt(s.cfg.MaxExpiresIn, 10)+" seconds")
	}
	if in.MaxDownloads != nil && (*in.MaxDownloads < 1 || *in.MaxDownloads > s.cfg.MaxMaxDownloads) {
		return nil, newError(KindInvalidRequest, "maxDownloads must be between 1 and "+strconv.FormatInt(s.cfg.MaxMaxDownloads, 10))
	}
	contentType := in.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	now := s.now().Unix()
	id, err := NewID(s.rand)
	if err != nil {
		return nil, err
	}
	token, hash, err := NewManageToken(id, s.rand)
	if err != nil {
		return nil, err
	}
	f := &File{
		FileID:             id,
		Status:             StatusPending,
		S3Key:              "files/" + id, // 元のファイル名は含めない(D8)
		Filename:           in.Filename,
		ContentType:        contentType,
		Size:               in.Size,
		RequestedExpiresIn: expiresIn,
		ExpiresAt:          now + int64(s.cfg.PendingGrace/time.Second),
		MaxDownloads:       in.MaxDownloads,
		ManageSecretHash:   hash,
		CreatedAt:          now,
	}
	if err := s.files.Create(ctx, f); err != nil {
		return nil, err
	}
	url, err := s.objects.PresignPut(ctx, f.S3Key, f.Size, s.cfg.PutTTL)
	if err != nil {
		return nil, err
	}
	return &UploadOutput{
		ID:          id,
		ShareURL:    s.cfg.PublicBaseURL + "/s/" + id,
		ManageToken: token,
		ManageURL:   s.cfg.PublicBaseURL + "/m/" + token,
		Upload: PresignedUpload{
			Method:    "PUT",
			URL:       url,
			Headers:   map[string]string{"Content-Type": contentType},
			ExpiresIn: int64(s.cfg.PutTTL / time.Second),
		},
	}, nil
}

// CompleteOutput は CompleteUpload が返す。
type CompleteOutput struct {
	ID        string
	Status    Status
	ExpiresAt int64
}

// CompleteUpload verifies the uploaded object and activates the file (D11).
// The size check is the only server-side size enforcement on Floci (spike S4).
func (s *Service) CompleteUpload(ctx context.Context, id, manageToken string) (*CompleteOutput, error) {
	f, err := s.files.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, newError(KindNotFound, "file not found")
	}
	if err != nil {
		return nil, err
	}
	if !VerifyManageToken(f, manageToken) {
		return nil, newError(KindUnauthorized, "invalid manage token")
	}
	switch f.Status {
	case StatusActive:
		return &CompleteOutput{ID: id, Status: StatusActive, ExpiresAt: f.ExpiresAt}, nil
	case StatusPending:
	default:
		return nil, newError(KindNotFound, "file not found")
	}

	now := s.now().Unix()
	if f.Expired(now) {
		return nil, newError(KindExpired, "the upload window has expired")
	}
	size, found, err := s.objects.Size(ctx, f.S3Key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, newError(KindInvalidRequest, "uploaded object not found")
	}
	if size != f.Size {
		if derr := s.objects.Delete(ctx, f.S3Key); derr != nil {
			s.log.Warn("failed to delete mismatched object", "file_id", id, "error", derr)
		}
		return nil, newError(KindInvalidRequest, "uploaded size does not match the declared size")
	}

	expiresAt := now + f.RequestedExpiresIn
	err = s.files.Activate(ctx, id, expiresAt, now)
	if errors.Is(err, ErrConditionFailed) {
		// 並行する complete との競合に負けた。今 active なら問題ない。
		cur, gerr := s.files.Get(ctx, id)
		if gerr != nil {
			return nil, gerr
		}
		if cur.Status == StatusActive {
			return &CompleteOutput{ID: id, Status: StatusActive, ExpiresAt: cur.ExpiresAt}, nil
		}
		return nil, newError(KindInvalidState, "the upload can no longer be completed")
	}
	if err != nil {
		return nil, err
	}
	return &CompleteOutput{ID: id, Status: StatusActive, ExpiresAt: expiresAt}, nil
}

// FileInfo is the receiver-facing metadata.
type FileInfo struct {
	ID               string
	RequiresPassword bool
	Filename         string
	Size             int64
	ExpiresAt        int64
}

// GetFile は、ダウンロード可能なファイルのメタデータを返す。
func (s *Service) GetFile(ctx context.Context, id string) (*FileInfo, error) {
	f, err := s.loadAvailable(ctx, id)
	if err != nil {
		return nil, err
	}
	return &FileInfo{ID: f.FileID, Filename: f.Filename, Size: f.Size, ExpiresAt: f.ExpiresAt}, nil
}

// DownloadOutput is a short-lived URL. Issuing it consumes one download (D6).
type DownloadOutput struct {
	URL       string
	Filename  string
	Size      int64
	ExpiresIn int64
}

// IssueDownload consumes one download atomically and presigns the GET URL.
func (s *Service) IssueDownload(ctx context.Context, id string) (*DownloadOutput, error) {
	if _, err := s.loadAvailable(ctx, id); err != nil {
		return nil, err
	}
	now := s.now().Unix()
	updated, err := s.files.ConsumeDownload(ctx, id, now)
	if errors.Is(err, ErrConditionFailed) {
		// Re-read to report the precise reason (expired / exhausted / gone).
		if _, rerr := s.loadAvailable(ctx, id); rerr != nil {
			return nil, rerr
		}
		return nil, newError(KindInvalidState, "the file state changed, please retry")
	}
	if err != nil {
		return nil, err
	}
	if updated.Exhausted() {
		// ベストエフォート。ファイルをまもなくクリーンアップ対象にする。
		// これが失敗しても、条件付きの消費によって以降のダウンロードは既に防げている。
		soon := now + int64(s.cfg.ExhaustedGrace/time.Second)
		if serr := s.files.ShortenExpiry(ctx, id, soon); serr != nil {
			s.log.Warn("failed to shorten expiry", "file_id", id, "error", serr)
		}
	}
	url, err := s.objects.PresignGet(ctx, updated.S3Key, updated.Filename, s.cfg.GetTTL)
	if err != nil {
		return nil, err
	}
	return &DownloadOutput{
		URL:       url,
		Filename:  updated.Filename,
		Size:      updated.Size,
		ExpiresIn: int64(s.cfg.GetTTL / time.Second),
	}, nil
}

// loadAvailable returns an active, unexpired, non-exhausted file or a domain error.
func (s *Service) loadAvailable(ctx context.Context, id string) (*File, error) {
	f, err := s.files.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, newError(KindNotFound, "file not found")
	}
	if err != nil {
		return nil, err
	}
	if f.Status != StatusActive {
		return nil, newError(KindNotFound, "file not found")
	}
	if f.Expired(s.now().Unix()) {
		return nil, newError(KindExpired, "this file has expired")
	}
	if f.Exhausted() {
		return nil, newError(KindExhausted, "the download limit has been reached")
	}
	return f, nil
}

func validateFilename(name string) error {
	if name == "" {
		return newError(KindInvalidRequest, "filename is required")
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 {
		return newError(KindInvalidRequest, "filename must be valid UTF-8 and at most 255 characters")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return newError(KindInvalidRequest, "filename must not contain control characters")
		}
	}
	return nil
}
