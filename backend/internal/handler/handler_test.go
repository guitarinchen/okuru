package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"okuru/backend/internal/domain"
	"okuru/backend/internal/handler"
)

// Minimal in-memory fakes (the domain package has its own, richer ones).

type files struct {
	mu sync.Mutex
	m  map[string]domain.File
}

func (s *files) Create(_ context.Context, f *domain.File) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[f.FileID] = *f
	return nil
}
func (s *files) Get(_ context.Context, id string) (*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.m[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &f, nil
}
func (s *files) Activate(_ context.Context, id string, exp, now int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.m[id]
	if f.Status != domain.StatusPending || f.ExpiresAt <= now {
		return domain.ErrConditionFailed
	}
	f.Status, f.ExpiresAt = domain.StatusActive, exp
	s.m[id] = f
	return nil
}
func (s *files) ConsumeDownload(_ context.Context, id string, now int64) (*domain.File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.m[id]
	if f.Status != domain.StatusActive || f.ExpiresAt <= now || f.Exhausted() {
		return nil, domain.ErrConditionFailed
	}
	f.DownloadCount++
	s.m[id] = f
	return &f, nil
}
func (s *files) ShortenExpiry(context.Context, string, int64) error { return nil }

type objects struct{ sizes map[string]int64 }

func (o *objects) PresignPut(_ context.Context, k string, _ int64, _ time.Duration) (string, error) {
	return "https://s3.test/put/" + k, nil
}
func (o *objects) PresignGet(_ context.Context, k, name string, _ time.Duration) (string, error) {
	return "https://s3.test/get/" + k, nil
}
func (o *objects) Size(_ context.Context, k string) (int64, bool, error) {
	n, ok := o.sizes[k]
	return n, ok, nil
}
func (o *objects) Delete(context.Context, string) error { return nil }

func newServer(t *testing.T) (http.Handler, *objects) {
	t.Helper()
	obj := &objects{sizes: map[string]int64{}}
	cfg := domain.DefaultConfig()
	cfg.PublicBaseURL = "https://okuru.test"
	svc := domain.NewService(cfg, &files{m: map[string]domain.File{}}, obj)
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return handler.New(svc, log, handler.Options{AllowedOrigins: []string{"http://localhost:5173"}}), obj
}

func do(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not JSON: %q", rec.Body.String())
	}
	return m
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	e, _ := decode(t, rec)["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func TestFullFlow(t *testing.T) {
	h, obj := newServer(t)

	// create
	rec := do(h, "POST", "/api/uploads", `{"filename":"テスト.txt","size":5,"maxDownloads":1}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode(t, rec)
	id := created["id"].(string)
	token := created["manageToken"].(string)
	if !strings.HasPrefix(created["shareUrl"].(string), "https://okuru.test/s/") {
		t.Errorf("shareUrl = %v", created["shareUrl"])
	}
	obj.sizes["files/"+id] = 5

	// not downloadable before complete
	if rec := do(h, "GET", "/api/files/"+id, "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("pending GET: %d", rec.Code)
	}

	// complete requires the token
	if rec := do(h, "POST", "/api/uploads/"+id+"/complete", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("complete without token: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/uploads/"+id+"/complete", "", map[string]string{"Authorization": "Bearer " + id + ".bad"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("complete with bad token: %d", rec.Code)
	}
	rec = do(h, "POST", "/api/uploads/"+id+"/complete", "", map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != http.StatusOK || decode(t, rec)["status"] != "active" {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}

	// metadata
	rec = do(h, "GET", "/api/files/"+id, "", nil)
	meta := decode(t, rec)
	if rec.Code != http.StatusOK || meta["filename"] != "テスト.txt" || meta["requiresPassword"] != false {
		t.Errorf("GET: %d %v", rec.Code, meta)
	}

	// download once, then exhausted (410)
	rec = do(h, "POST", "/api/files/"+id+"/download", "", nil)
	if rec.Code != http.StatusOK || decode(t, rec)["url"] == "" {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	rec = do(h, "POST", "/api/files/"+id+"/download", "", nil)
	if rec.Code != http.StatusGone || errCode(t, rec) != "exhausted" {
		t.Errorf("2nd download: %d %s", rec.Code, rec.Body)
	}
}

func TestErrors(t *testing.T) {
	h, _ := newServer(t)
	tests := []struct {
		name, method, path, body string
		wantStatus               int
		wantCode                 string
	}{
		{"unknown route", "GET", "/nope", "", 404, "not_found"},
		{"unknown file", "GET", "/api/files/missing", "", 404, "not_found"},
		{"bad json", "POST", "/api/uploads", "{", 400, "invalid_request"},
		{"unknown field", "POST", "/api/uploads", `{"filename":"a","size":1,"x":1}`, 400, "invalid_request"},
		{"missing filename", "POST", "/api/uploads", `{"size":1}`, 400, "invalid_request"},
		{"too large", "POST", "/api/uploads", `{"filename":"a","size":104857601}`, 413, "payload_too_large"},
		{"password not yet supported", "POST", "/api/uploads", `{"filename":"a","size":1,"password":"password123"}`, 400, "invalid_request"}, // betterleaks:allow
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(h, tt.method, tt.path, tt.body, nil)
			if rec.Code != tt.wantStatus || errCode(t, rec) != tt.wantCode {
				t.Errorf("got %d %q, want %d %q (%s)", rec.Code, errCode(t, rec), tt.wantStatus, tt.wantCode, rec.Body)
			}
		})
	}
}

func TestHeadersAndCORS(t *testing.T) {
	h, _ := newServer(t)

	rec := do(h, "GET", "/api/health", "", nil)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Request-Id") == "" {
		t.Errorf("headers = %v", rec.Header())
	}
	if rec2 := do(h, "GET", "/api/health", "", nil); rec2.Header().Get("X-Request-Id") == rec.Header().Get("X-Request-Id") {
		t.Error("request IDs must be unique per request")
	}

	// allowed origin: preflight + simple request
	rec = do(h, "OPTIONS", "/api/uploads", "", map[string]string{"Origin": "http://localhost:5173", "Access-Control-Request-Method": "POST"})
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Errorf("preflight: %d %v", rec.Code, rec.Header())
	}
	// other origin: no CORS headers
	rec = do(h, "GET", "/api/health", "", map[string]string{"Origin": "https://evil.example"})
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("unexpected CORS header for a disallowed origin")
	}
}
