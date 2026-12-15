// Package domaintest は、テスト用にドメインのポートのインメモリ fake を提供する。
// fake は DynamoDB 実装の条件を忠実に再現する(docs/data-model.md §4)。
package domaintest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"okuru/backend/internal/domain"
)

// Files は、インメモリの domain.FileStore である。
type Files struct {
	mu    sync.Mutex
	items map[string]domain.File
}

func NewFiles() *Files { return &Files{items: map[string]domain.File{}} }

var _ domain.FileStore = (*Files)(nil)

// Set は、保存済みのファイルを上書きする(API 経由では作れない状態をテストで用意するため)。
func (s *Files) Set(f domain.File) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[f.FileID] = f
}

func (s *Files) Create(_ context.Context, f *domain.File) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[f.FileID]; ok {
		return domain.ErrConditionFailed
	}
	s.items[f.FileID] = *f
	return nil
}

func (s *Files) Get(_ context.Context, id string) (*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &f, nil
}

func (s *Files) Activate(_ context.Context, id string, expiresAt, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok || f.Status != domain.StatusPending || f.ExpiresAt <= now {
		return domain.ErrConditionFailed
	}
	f.Status = domain.StatusActive
	f.ExpiresAt = expiresAt
	s.items[id] = f
	return nil
}

func (s *Files) ConsumeDownload(_ context.Context, id string, now int64) (*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok || f.Status != domain.StatusActive || f.ExpiresAt <= now || f.Exhausted() || f.Locked(now) {
		return nil, domain.ErrConditionFailed
	}
	f.DownloadCount++
	s.items[id] = f
	return &f, nil
}

func (s *Files) ShortenExpiry(_ context.Context, id string, soon int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.items[id]
	if f.ExpiresAt > soon {
		f.ExpiresAt = soon
		s.items[id] = f
	}
	return nil
}

func (s *Files) RecordPasswordFailure(_ context.Context, id string, now, maxAttempts, lockSeconds int64) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok {
		return 0, 0, domain.ErrNotFound
	}
	f.FailedAttempts++
	if f.FailedAttempts < maxAttempts {
		s.items[id] = f
		return f.FailedAttempts, 0, nil
	}
	f.FailedAttempts = 0
	f.LockedUntil = now + lockSeconds
	s.items[id] = f
	return 0, f.LockedUntil, nil
}

func (s *Files) ResetPasswordFailures(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.items[id]
	f.FailedAttempts, f.LockedUntil = 0, 0
	s.items[id] = f
	return nil
}

func (s *Files) MarkDeleted(_ context.Context, id, reason string, now, _ int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok || f.Status == domain.StatusDeleted {
		return domain.ErrConditionFailed
	}
	f.Status, f.DeletedAt, f.DeletedReason = domain.StatusDeleted, now, reason
	s.items[id] = f
	return nil
}

// Objects は、インメモリの domain.ObjectStore である。
type Objects struct {
	mu      sync.Mutex
	sizes   map[string]int64
	data    map[string][]byte
	deleted []string
}

func NewObjects() *Objects { return &Objects{sizes: map[string]int64{}, data: map[string][]byte{}} }

var _ domain.ObjectStore = (*Objects)(nil)

// Put は、クライアントが key に size バイトをアップロードしたことにする。
func (o *Objects) Put(key string, size int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sizes[key] = size
}

// Has は、オブジェクトが存在するかを返す。
func (o *Objects) Has(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, ok := o.sizes[key]
	return ok
}

// Deleted は、Delete に渡されたキーを順番に返す。
func (o *Objects) Deleted() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.deleted...)
}

func (o *Objects) PresignPut(_ context.Context, key string, _ int64, _ time.Duration) (string, error) {
	return "https://s3.test/put/" + key, nil
}

func (o *Objects) PresignGet(_ context.Context, key, filename string, _ time.Duration) (string, error) {
	return "https://s3.test/get/" + key + "?name=" + filename, nil
}

func (o *Objects) Size(_ context.Context, key string) (int64, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, ok := o.sizes[key]
	return n, ok, nil
}

func (o *Objects) Delete(_ context.Context, key string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.sizes, key)
	o.deleted = append(o.deleted, key)
	return nil
}

// Events は、インメモリの domain.EventStore である。
type Events struct {
	mu   sync.Mutex
	list []domain.Event
}

func NewEvents() *Events { return &Events{} }

var _ domain.EventStore = (*Events)(nil)

func (e *Events) Put(_ context.Context, ev *domain.Event) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, *ev)
	return nil
}

// All は、ファイルのすべてのイベントを挿入順(古い順)に返す。
func (e *Events) All(fileID string) []domain.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []domain.Event
	for _, ev := range e.list {
		if ev.FileID == fileID {
			out = append(out, ev)
		}
	}
	return out
}

func (e *Events) List(_ context.Context, fileID string, limit int) ([]domain.Event, error) {
	all := e.All(fileID)
	out := make([]domain.Event, 0, len(all))
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- { // 新しい順
		out = append(out, all[i])
	}
	return out, nil
}

// Notifier は、通知を記録する。
type Notifier struct {
	mu   sync.Mutex
	sent []domain.Notification
	Err  error // 設定されていれば Notify から返す
}

var _ domain.Notifier = (*Notifier)(nil)

func (n *Notifier) Notify(_ context.Context, msg domain.Notification) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, msg)
	return n.Err
}

// Sent は、これまでに配信した通知を返す。
func (n *Notifier) Sent() []domain.Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]domain.Notification(nil), n.sent...)
}

// Hasher は、高速で決定的な domain.PasswordHasher である(テスト以外では使わないこと)。
type Hasher struct{}

var _ domain.PasswordHasher = Hasher{}

func (Hasher) Hash(pw string) (string, error)      { return "hash:" + pw, nil }
func (Hasher) Verify(enc, pw string) (bool, error) { return enc == "hash:"+pw, nil }

func (s *Files) ListSweepable(_ context.Context, now int64, limit int) ([]*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*domain.File
	for _, f := range s.items {
		if f.Status != domain.StatusDeleted && f.ExpiresAt <= now {
			c := f
			out = append(out, &c)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *Files) SetSHA256(_ context.Context, id, sum string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok || f.Status == domain.StatusDeleted {
		return domain.ErrConditionFailed
	}
	f.SHA256 = sum
	s.items[id] = f
	return nil
}

// PutData は実際のバイト列を保存し、SHA256 がハッシュ化する対象を持てるようにする。
func (o *Objects) PutData(key string, b []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sizes[key] = int64(len(b))
	o.data[key] = b
}

func (o *Objects) SHA256(_ context.Context, key string) (string, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.sizes[key]; !ok {
		return "", false, nil
	}
	sum := sha256.Sum256(o.data[key])
	return hex.EncodeToString(sum[:]), true, nil
}
