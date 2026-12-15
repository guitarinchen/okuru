package domain_test

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"okuru/backend/internal/domain"
)

// --- fakes ---------------------------------------------------------------

type fakeFiles struct {
	mu    sync.Mutex
	items map[string]domain.File
}

func newFakeFiles() *fakeFiles { return &fakeFiles{items: map[string]domain.File{}} }

func (s *fakeFiles) Create(_ context.Context, f *domain.File) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[f.FileID]; ok {
		return domain.ErrConditionFailed
	}
	s.items[f.FileID] = *f
	return nil
}

func (s *fakeFiles) Get(_ context.Context, id string) (*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &f, nil
}

func (s *fakeFiles) Activate(_ context.Context, id string, expiresAt, now int64) error {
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

func (s *fakeFiles) ConsumeDownload(_ context.Context, id string, now int64) (*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.items[id]
	if !ok || f.Status != domain.StatusActive || f.ExpiresAt <= now || f.Exhausted() {
		return nil, domain.ErrConditionFailed
	}
	f.DownloadCount++
	s.items[id] = f
	return &f, nil
}

func (s *fakeFiles) ShortenExpiry(_ context.Context, id string, soon int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.items[id]
	if f.ExpiresAt > soon {
		f.ExpiresAt = soon
		s.items[id] = f
	}
	return nil
}

type fakeObjects struct {
	mu      sync.Mutex
	sizes   map[string]int64
	deleted []string
}

func newFakeObjects() *fakeObjects { return &fakeObjects{sizes: map[string]int64{}} }

func (o *fakeObjects) PresignPut(_ context.Context, key string, size int64, _ time.Duration) (string, error) {
	return "https://s3.test/put/" + key, nil
}

func (o *fakeObjects) PresignGet(_ context.Context, key, filename string, _ time.Duration) (string, error) {
	return "https://s3.test/get/" + key + "?name=" + filename, nil
}

func (o *fakeObjects) Size(_ context.Context, key string) (int64, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, ok := o.sizes[key]
	return n, ok, nil
}

func (o *fakeObjects) Delete(_ context.Context, key string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.sizes, key)
	o.deleted = append(o.deleted, key)
	return nil
}

// --- helpers -------------------------------------------------------------

type env struct {
	svc     *domain.Service
	files   *fakeFiles
	objects *fakeObjects
	now     *atomic.Int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{files: newFakeFiles(), objects: newFakeObjects(), now: &atomic.Int64{}}
	e.now.Store(1_800_000_000)
	cfg := domain.DefaultConfig()
	cfg.PublicBaseURL = "https://okuru.test"
	e.svc = domain.NewService(cfg, e.files, e.objects,
		domain.WithClock(func() time.Time { return time.Unix(e.now.Load(), 0) }),
		domain.WithRand(rand.New(rand.NewSource(1))),
	)
	return e
}

func i64(v int64) *int64 { return &v }

func kindOf(err error) domain.Kind {
	var de *domain.Error
	if errors.As(err, &de) {
		return de.Kind
	}
	return ""
}

// activeFile creates and completes an upload, returning its ID.
func (e *env) activeFile(t *testing.T, in domain.UploadInput) (id, token string) {
	t.Helper()
	ctx := context.Background()
	out, err := e.svc.CreateUpload(ctx, in)
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	e.objects.sizes["files/"+out.ID] = in.Size
	if _, err := e.svc.CompleteUpload(ctx, out.ID, out.ManageToken); err != nil {
		t.Fatalf("CompleteUpload: %v", err)
	}
	return out.ID, out.ManageToken
}

// --- CreateUpload ---------------------------------------------------------

func TestCreateUpload_OK(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.CreateUpload(context.Background(), domain.UploadInput{
		Filename: "請求書.pdf", Size: 100, ContentType: "application/pdf",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.ID) != 22 {
		t.Errorf("ID length = %d, want 22", len(out.ID))
	}
	if out.ShareURL != "https://okuru.test/s/"+out.ID {
		t.Errorf("ShareURL = %q", out.ShareURL)
	}
	if out.Upload.Method != "PUT" || out.Upload.URL != "https://s3.test/put/files/"+out.ID {
		t.Errorf("upload = %+v", out.Upload)
	}
	f, _ := e.files.Get(context.Background(), out.ID)
	if f.Status != domain.StatusPending {
		t.Errorf("status = %q, want pending", f.Status)
	}
	if f.S3Key != "files/"+out.ID {
		t.Errorf("S3Key = %q must not contain the filename", f.S3Key)
	}
	if f.ExpiresAt != e.now.Load()+3600 {
		t.Errorf("pending grace deadline = %d", f.ExpiresAt)
	}
	if f.ManageSecretHash == "" || f.ManageSecretHash == out.ManageToken {
		t.Error("manage token must be stored as a hash only")
	}
}

func TestCreateUpload_Validation(t *testing.T) {
	cfg := domain.DefaultConfig()
	tests := []struct {
		name string
		in   domain.UploadInput
		want domain.Kind
	}{
		{"empty filename", domain.UploadInput{Size: 1}, domain.KindInvalidRequest},
		{"control char", domain.UploadInput{Filename: "a\nb", Size: 1}, domain.KindInvalidRequest},
		{"too long filename", domain.UploadInput{Filename: string(make([]rune, 256)), Size: 1}, domain.KindInvalidRequest},
		{"zero size", domain.UploadInput{Filename: "a", Size: 0}, domain.KindInvalidRequest},
		{"too large", domain.UploadInput{Filename: "a", Size: cfg.MaxFileBytes + 1}, domain.KindPayloadTooLarge},
		{"expires too short", domain.UploadInput{Filename: "a", Size: 1, ExpiresIn: i64(59)}, domain.KindInvalidRequest},
		{"expires too long", domain.UploadInput{Filename: "a", Size: 1, ExpiresIn: i64(cfg.MaxExpiresIn + 1)}, domain.KindInvalidRequest},
		{"max downloads 0", domain.UploadInput{Filename: "a", Size: 1, MaxDownloads: i64(0)}, domain.KindInvalidRequest},
		{"max downloads 101", domain.UploadInput{Filename: "a", Size: 1, MaxDownloads: i64(101)}, domain.KindInvalidRequest},
		{"password not supported yet", domain.UploadInput{Filename: "a", Size: 1, Password: "longenough"}, domain.KindInvalidRequest}, // betterleaks:allow
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newEnv(t).svc.CreateUpload(context.Background(), tt.in)
			if got := kindOf(err); got != tt.want {
				t.Errorf("kind = %q (err=%v), want %q", got, err, tt.want)
			}
		})
	}
}

func TestCreateUpload_BoundaryValuesAccepted(t *testing.T) {
	cfg := domain.DefaultConfig()
	for _, in := range []domain.UploadInput{
		{Filename: "a", Size: cfg.MaxFileBytes},
		{Filename: "a", Size: 1, ExpiresIn: i64(cfg.MinExpiresIn)},
		{Filename: "a", Size: 1, ExpiresIn: i64(cfg.MaxExpiresIn)},
		{Filename: "a", Size: 1, MaxDownloads: i64(1)},
		{Filename: "a", Size: 1, MaxDownloads: i64(100)},
	} {
		if _, err := newEnv(t).svc.CreateUpload(context.Background(), in); err != nil {
			t.Errorf("%+v: unexpected error %v", in, err)
		}
	}
}

// --- CompleteUpload -------------------------------------------------------

func TestCompleteUpload_Activates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 10, ExpiresIn: i64(600)})
	e.objects.sizes["files/"+out.ID] = 10
	e.now.Add(30)

	res, err := e.svc.CompleteUpload(ctx, out.ID, out.ManageToken)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != domain.StatusActive || res.ExpiresAt != e.now.Load()+600 {
		t.Errorf("res = %+v", res)
	}
	// 冪等
	if _, err := e.svc.CompleteUpload(ctx, out.ID, out.ManageToken); err != nil {
		t.Errorf("second complete: %v", err)
	}
}

func TestCompleteUpload_Errors(t *testing.T) {
	ctx := context.Background()

	t.Run("wrong token", func(t *testing.T) {
		e := newEnv(t)
		out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 1})
		for _, tok := range []string{"", "garbage", out.ID + ".wrong", "other." + out.ManageToken[23:]} {
			if _, err := e.svc.CompleteUpload(ctx, out.ID, tok); kindOf(err) != domain.KindUnauthorized {
				t.Errorf("token %q: kind = %q", tok, kindOf(err))
			}
		}
	})
	t.Run("unknown id", func(t *testing.T) {
		if _, err := newEnv(t).svc.CompleteUpload(ctx, "nope", "x.y"); kindOf(err) != domain.KindNotFound {
			t.Errorf("kind = %q", kindOf(err))
		}
	})
	t.Run("object missing", func(t *testing.T) {
		e := newEnv(t)
		out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 1})
		if _, err := e.svc.CompleteUpload(ctx, out.ID, out.ManageToken); kindOf(err) != domain.KindInvalidRequest {
			t.Errorf("kind = %q", kindOf(err))
		}
	})
	t.Run("size mismatch deletes the object", func(t *testing.T) {
		e := newEnv(t)
		out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 5})
		e.objects.sizes["files/"+out.ID] = 10
		if _, err := e.svc.CompleteUpload(ctx, out.ID, out.ManageToken); kindOf(err) != domain.KindInvalidRequest {
			t.Errorf("kind = %q", kindOf(err))
		}
		if len(e.objects.deleted) != 1 || e.objects.deleted[0] != "files/"+out.ID {
			t.Errorf("deleted = %v", e.objects.deleted)
		}
		f, _ := e.files.Get(ctx, out.ID)
		if f.Status != domain.StatusPending {
			t.Errorf("status = %q, must stay pending", f.Status)
		}
	})
	t.Run("pending window expired", func(t *testing.T) {
		e := newEnv(t)
		out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 1})
		e.objects.sizes["files/"+out.ID] = 1
		e.now.Add(3600)
		if _, err := e.svc.CompleteUpload(ctx, out.ID, out.ManageToken); kindOf(err) != domain.KindExpired {
			t.Errorf("kind = %q", kindOf(err))
		}
	})
}

// --- GetFile / IssueDownload ---------------------------------------------

func TestGetFile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a.txt", Size: 3})
	if _, err := e.svc.GetFile(ctx, out.ID); kindOf(err) != domain.KindNotFound {
		t.Errorf("pending file: kind = %q, want not_found", kindOf(err))
	}
	if _, err := e.svc.GetFile(ctx, "missing"); kindOf(err) != domain.KindNotFound {
		t.Errorf("missing file: kind = %q", kindOf(err))
	}

	id, _ := e.activeFile(t, domain.UploadInput{Filename: "テスト.txt", Size: 3, ExpiresIn: i64(120)})
	info, err := e.svc.GetFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if info.Filename != "テスト.txt" || info.Size != 3 || info.RequiresPassword {
		t.Errorf("info = %+v", info)
	}

	e.now.Add(120) // 期限は排他的。expires_at <= now は期限切れ
	if _, err := e.svc.GetFile(ctx, id); kindOf(err) != domain.KindExpired {
		t.Errorf("expired file: kind = %q", kindOf(err))
	}
}

func TestIssueDownload_ConsumesAndExhausts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "a.txt", Size: 3, MaxDownloads: i64(2)})

	for i := 0; i < 2; i++ {
		out, err := e.svc.IssueDownload(ctx, id)
		if err != nil {
			t.Fatalf("download %d: %v", i+1, err)
		}
		if out.Filename != "a.txt" || out.ExpiresIn != 60 {
			t.Errorf("out = %+v", out)
		}
	}
	if _, err := e.svc.IssueDownload(ctx, id); kindOf(err) != domain.KindExhausted {
		t.Errorf("3rd download: kind = %q, want exhausted", kindOf(err))
	}
	if _, err := e.svc.GetFile(ctx, id); kindOf(err) != domain.KindExhausted {
		t.Errorf("GetFile after exhaustion: kind = %q", kindOf(err))
	}
	f, _ := e.files.Get(ctx, id)
	if f.DownloadCount != 2 {
		t.Errorf("download_count = %d, want 2 (rejected attempts must not count)", f.DownloadCount)
	}
	if want := e.now.Load() + 120; f.ExpiresAt != want {
		t.Errorf("expires_at = %d, want %d (shortened after the last download)", f.ExpiresAt, want)
	}
}

func TestIssueDownload_Unlimited(t *testing.T) {
	e := newEnv(t)
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1})
	for i := 0; i < 20; i++ {
		if _, err := e.svc.IssueDownload(context.Background(), id); err != nil {
			t.Fatalf("download %d: %v", i+1, err)
		}
	}
}

func TestIssueDownload_Expired(t *testing.T) {
	e := newEnv(t)
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1, ExpiresIn: i64(60)})
	e.now.Add(61)
	if _, err := e.svc.IssueDownload(context.Background(), id); kindOf(err) != domain.KindExpired {
		t.Errorf("kind = %q", kindOf(err))
	}
}

// 並行性: 上限が N 回で M 個の並列リクエストなら、成功するのはちょうど N 個でなければならない。
func TestIssueDownload_ConcurrentExactlyN(t *testing.T) {
	const n, m = 5, 50
	e := newEnv(t)
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1, MaxDownloads: i64(n)})

	var ok, exhausted, other atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < m; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.IssueDownload(context.Background(), id)
			switch {
			case err == nil:
				ok.Add(1)
			case kindOf(err) == domain.KindExhausted:
				exhausted.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	wg.Wait()

	if ok.Load() != n {
		t.Errorf("successful downloads = %d, want exactly %d", ok.Load(), n)
	}
	if ok.Load()+exhausted.Load()+other.Load() != m {
		t.Errorf("accounting mismatch: ok=%d exhausted=%d other=%d", ok.Load(), exhausted.Load(), other.Load())
	}
	f, _ := e.files.Get(context.Background(), id)
	if f.DownloadCount != n {
		t.Errorf("download_count = %d, want %d", f.DownloadCount, n)
	}
}

// --- トークン ---------------------------------------------------------------

func TestManageToken(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	id, err := domain.NewID(r)
	if err != nil {
		t.Fatal(err)
	}
	token, hash, err := domain.NewManageToken(id, r)
	if err != nil {
		t.Fatal(err)
	}
	f := &domain.File{FileID: id, ManageSecretHash: hash}
	if !domain.VerifyManageToken(f, token) {
		t.Error("valid token rejected")
	}
	for _, bad := range []string{"", ".", id + ".", id, "x." + token[len(id)+1:], id + ".x"} {
		if domain.VerifyManageToken(f, bad) {
			t.Errorf("bad token %q accepted", bad)
		}
	}
}
