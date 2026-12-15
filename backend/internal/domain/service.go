package domain

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/mail"
	"strconv"
	"time"
	"unicode/utf8"
)

// Config は、サービスの制限値と設定を保持する(docs/requirements.md §5)。
type Config struct {
	MaxFileBytes     int64
	MinExpiresIn     int64 // 秒
	MaxExpiresIn     int64
	DefaultExpiresIn int64
	MaxMaxDownloads  int64
	PutTTL           time.Duration
	GetTTL           time.Duration
	PendingGrace     time.Duration // pending のアップロードを未完了のまま置ける期間
	ExhaustedGrace   time.Duration // 最後のダウンロードを発行したファイルに与える期限
	PublicBaseURL    string

	MinPasswordLen      int
	MaxPasswordLen      int
	MaxPasswordAttempts int64
	LockDuration        time.Duration

	IPHashSalt     string
	EventsExtraTTL time.Duration // イベントはファイルよりこの期間だけ長く残る(NFR-4)
	TombstoneTTL   time.Duration // 削除済みレコードを、DynamoDB TTL が消すまで保持する期間
	MaxEventsShown int
}

// DefaultConfig は、ドキュメントに記載した既定値を返す。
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

		MinPasswordLen:      8,
		MaxPasswordLen:      128,
		MaxPasswordAttempts: 5,
		LockDuration:        15 * time.Minute,

		EventsExtraTTL: 30 * 24 * time.Hour,
		TombstoneTTL:   24 * time.Hour,
		MaxEventsShown: 100,
	}
}

// Deps は、Service の協調オブジェクトである。Events と Notifier は省略可能。
type Deps struct {
	Files    FileStore
	Objects  ObjectStore
	Events   EventStore
	Notifier Notifier
	Hasher   PasswordHasher
}

// Service はユースケースを実装する。依存するのはインターフェースのみ。
type Service struct {
	cfg      Config
	files    FileStore
	objects  ObjectStore
	events   EventStore
	notifier Notifier
	hasher   PasswordHasher
	now      func() time.Time
	rand     io.Reader
	log      *slog.Logger
}

// Option は、Service をカスタマイズする(主にテスト用)。
type Option func(*Service)

func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }
func WithRand(r io.Reader) Option           { return func(s *Service) { s.rand = r } }
func WithLogger(l *slog.Logger) Option      { return func(s *Service) { s.log = l } }

func NewService(cfg Config, d Deps, opts ...Option) *Service {
	s := &Service{
		cfg: cfg, files: d.Files, objects: d.Objects, events: d.Events, notifier: d.Notifier, hasher: d.Hasher,
		now: time.Now, rand: rand.Reader, log: slog.Default(),
	}
	if s.events == nil {
		s.events = nopEvents{}
	}
	if s.notifier == nil {
		s.notifier = nopNotifier{}
	}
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
	if err := s.validateNotifyTarget(in.NotifyTarget); err != nil {
		return nil, err
	}
	passwordHash, err := s.hashPassword(in.Password)
	if err != nil {
		return nil, err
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
		PasswordHash:       passwordHash,
		ManageSecretHash:   hash,
		NotifyTarget:       in.NotifyTarget,
		CreatedAt:          now,
	}
	if err := s.files.Create(ctx, f); err != nil {
		return nil, err
	}
	s.record(ctx, f, EventCreated, nil)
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

// CompleteUpload は、アップロードされたオブジェクトを検証してファイルを有効化する(D11)。
// サイズ検査は、Floci 上でサーバー側が行う唯一のサイズ強制である(スパイク S4)。
func (s *Service) CompleteUpload(ctx context.Context, id, manageToken string) (*CompleteOutput, error) {
	f, err := s.authorize(ctx, id, manageToken)
	if err != nil {
		return nil, err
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
	f.ExpiresAt = expiresAt
	s.record(ctx, f, EventCompleted, nil)
	return &CompleteOutput{ID: id, Status: StatusActive, ExpiresAt: expiresAt}, nil
}

// FileInfo は、受信者向けのメタデータである。パスワード保護されたファイルでは、
// パスワードを検証するまで名前とサイズを伏せる(NFR-2)。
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
	info := &FileInfo{ID: f.FileID, RequiresPassword: f.RequiresPassword(), ExpiresAt: f.ExpiresAt}
	if !info.RequiresPassword {
		info.Filename, info.Size = f.Filename, f.Size
	}
	return info, nil
}

// DownloadOutput は、短命な URL である。発行するとダウンロードを 1 回消費する(D6)。
type DownloadOutput struct {
	URL       string
	Filename  string
	Size      int64
	ExpiresIn int64
}

// IssueDownload は、(あれば)パスワードを検証し、ダウンロードを 1 回アトミックに
// 消費して GET URL を署名する。パスワードが誤っていてもダウンロードは消費しない。
func (s *Service) IssueDownload(ctx context.Context, id, password string) (*DownloadOutput, error) {
	f, err := s.loadAvailable(ctx, id)
	if err != nil {
		return nil, err
	}
	now := s.now().Unix()
	if f.Locked(now) {
		return nil, newLockedError(f.LockedUntil - now)
	}
	if f.RequiresPassword() {
		if err := s.checkPassword(ctx, f, password, now); err != nil {
			return nil, err
		}
	}

	updated, err := s.files.ConsumeDownload(ctx, id, now)
	if errors.Is(err, ErrConditionFailed) {
		// 正確な理由(期限切れ / 回数上限 / ロック / 消滅)を報告するために再読み込みする。
		cur, rerr := s.loadAvailable(ctx, id)
		if rerr != nil {
			return nil, rerr
		}
		if cur.Locked(now) {
			return nil, newLockedError(cur.LockedUntil - now)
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
	s.record(ctx, updated, EventDownloadIssued, map[string]string{"count": strconv.FormatInt(updated.DownloadCount, 10)})
	s.notify(ctx, updated)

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

// checkPassword は、パスワードを検証し、失敗カウンタを維持する(AP5)。
// パスワード未指定は、試行として数えずに拒否する。
func (s *Service) checkPassword(ctx context.Context, f *File, password string, now int64) error {
	if password == "" {
		return newError(KindInvalidPassword, "a password is required")
	}
	if s.hasher == nil {
		return errors.New("password hasher is not configured")
	}
	ok, err := s.hasher.Verify(f.PasswordHash, password)
	if err != nil {
		return err
	}
	if !ok {
		_, lockedUntil, ferr := s.files.RecordPasswordFailure(ctx, f.FileID, now,
			s.cfg.MaxPasswordAttempts, int64(s.cfg.LockDuration/time.Second))
		if ferr != nil {
			return ferr
		}
		s.record(ctx, f, EventPasswordFailed, nil)
		if lockedUntil > now {
			return newLockedError(lockedUntil - now)
		}
		return newError(KindInvalidPassword, "incorrect password")
	}
	if f.FailedAttempts > 0 || f.LockedUntil != 0 {
		if rerr := s.files.ResetPasswordFailures(ctx, f.FileID); rerr != nil {
			s.log.Warn("failed to reset password failures", "file_id", f.FileID, "error", rerr)
		}
	}
	return nil
}

// ManageOutput は、送信者向けのファイルの表示用データである。
type ManageOutput struct {
	ID               string
	Status           Status
	Filename         string
	Size             int64
	ExpiresAt        int64
	MaxDownloads     *int64
	DownloadCount    int64
	RequiresPassword bool
	SHA256           string // finalize が実行されるまで空
	DeletedReason    string
	Events           []Event
}

// GetManage は、ファイルの詳細と履歴を返す。認証は管理トークン。
func (s *Service) GetManage(ctx context.Context, id, manageToken string) (*ManageOutput, error) {
	f, err := s.authorize(ctx, id, manageToken)
	if err != nil {
		return nil, err
	}
	events, err := s.events.List(ctx, id, s.cfg.MaxEventsShown)
	if err != nil {
		return nil, err
	}
	return &ManageOutput{
		ID: f.FileID, Status: f.Status, Filename: f.Filename, Size: f.Size, ExpiresAt: f.ExpiresAt,
		MaxDownloads: f.MaxDownloads, DownloadCount: f.DownloadCount, RequiresPassword: f.RequiresPassword(),
		SHA256: f.SHA256, DeletedReason: f.DeletedReason, Events: events,
	}, nil
}

// Revoke は、ファイルのバイト列を削除し、deleted にする。冪等である。
// 孤立オブジェクトを残さないよう、先に S3 を削除する(docs/architecture.md §3.3)。
func (s *Service) Revoke(ctx context.Context, id, manageToken string) error {
	f, err := s.authorize(ctx, id, manageToken)
	if err != nil {
		return err
	}
	if f.Status == StatusDeleted {
		return nil
	}
	if err := s.objects.Delete(ctx, f.S3Key); err != nil {
		return err
	}
	now := s.now().Unix()
	err = s.files.MarkDeleted(ctx, id, ReasonRevoked, now, now+int64(s.cfg.TombstoneTTL/time.Second))
	if errors.Is(err, ErrConditionFailed) {
		return nil // 並行して削除済み
	}
	if err != nil {
		return err
	}
	s.record(ctx, f, EventRevoked, nil)
	return nil
}

// authorize は、ファイルを読み込み、管理トークンを(定数時間で)検証する。
func (s *Service) authorize(ctx context.Context, id, manageToken string) (*File, error) {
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
	return f, nil
}

// loadAvailable は、active で期限内かつ回数上限に達していないファイルか、ドメインエラーを返す。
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

// record は、履歴エントリを追加する。ベストエフォートで、失敗はログに出し、返さない。
func (s *Service) record(ctx context.Context, f *File, t EventType, detail map[string]string) {
	meta := requestMeta(ctx)
	ua := meta.UserAgent
	if len(ua) > 200 {
		ua = ua[:200]
	}
	now := s.now()
	e := &Event{
		FileID:    f.FileID,
		Type:      t,
		At:        now,
		IPHash:    hashIP(s.cfg.IPHashSalt, meta.IP),
		UserAgent: ua,
		Detail:    detail,
		TTL:       now.Add(s.cfg.EventsExtraTTL).Unix(),
	}
	if f.ExpiresAt > 0 {
		e.TTL = time.Unix(f.ExpiresAt, 0).Add(s.cfg.EventsExtraTTL).Unix()
	}
	if err := s.events.Put(ctx, e); err != nil {
		s.log.Warn("failed to record event", "file_id", f.FileID, "type", string(t), "error", err)
	}
}

// notify は、送信者が希望していれば、ダウンロードを通知する。ベストエフォート。
func (s *Service) notify(ctx context.Context, f *File) {
	if f.NotifyTarget == "" {
		return
	}
	err := s.notifier.Notify(ctx, Notification{
		FileID: f.FileID, Filename: f.Filename, Target: f.NotifyTarget,
		DownloadCount: f.DownloadCount, MaxDownloads: f.MaxDownloads, At: s.now(),
	})
	if err != nil {
		s.log.Warn("failed to send notification", "file_id", f.FileID, "error", err)
	}
}

func (s *Service) hashPassword(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	n := utf8.RuneCountInString(password)
	if !utf8.ValidString(password) || n < s.cfg.MinPasswordLen || n > s.cfg.MaxPasswordLen {
		return "", newError(KindInvalidRequest, "password must be between "+
			strconv.Itoa(s.cfg.MinPasswordLen)+" and "+strconv.Itoa(s.cfg.MaxPasswordLen)+" characters")
	}
	if s.hasher == nil {
		return "", errors.New("password hasher is not configured")
	}
	return s.hasher.Hash(password)
}

func (s *Service) validateNotifyTarget(target string) error {
	if target == "" {
		return nil
	}
	addr, err := mail.ParseAddress(target)
	if err != nil || addr.Address != target || len(target) > 254 {
		return newError(KindInvalidRequest, "notifyTarget must be a valid email address")
	}
	return nil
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
