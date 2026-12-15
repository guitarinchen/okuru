package handler_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"okuru/backend/internal/domain"
	"okuru/backend/internal/domain/domaintest"
	"okuru/backend/internal/handler"
)

// 固定のテスト入力であり、シークレットではない。
const (
	goodPassword  = "correct-password" // betterleaks:allow
	wrongPassword = "wrong-password"   // betterleaks:allow
)

func pwBody(pw string) string { return fmt.Sprintf(`{"password":%q}`, pw) }

func uploadBody(filename string, size int, pw string) string {
	return fmt.Sprintf(`{"filename":%q,"size":%d,"password":%q}`, filename, size, pw)
}

type server struct {
	h       http.Handler
	objects *domaintest.Objects
	events  *domaintest.Events
}

func newServer(t *testing.T) *server {
	return newServerWith(t, handler.Options{AllowedOrigins: []string{"http://localhost:5173"}})
}

func newServerWith(t *testing.T, opts handler.Options) *server {
	t.Helper()
	s := &server{objects: domaintest.NewObjects(), events: domaintest.NewEvents()}
	cfg := domain.DefaultConfig()
	cfg.PublicBaseURL = "https://okuru.test"
	cfg.IPHashSalt = "test-salt"
	svc := domain.NewService(cfg, domain.Deps{
		Files: domaintest.NewFiles(), Objects: s.objects, Events: s.events, Hasher: domaintest.Hasher{},
	})
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	s.h = handler.New(svc, log, opts)
	return s
}

func (s *server) do(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return rec
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not JSON (status %d): %q", rec.Code, rec.Body.String())
	}
	return m
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	e, _ := decode(t, rec)["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// upload は、アップロードを作成して完了させ、ID と管理トークンを返す。
func (s *server) upload(t *testing.T, body string) (id, token string) {
	t.Helper()
	rec := s.do("POST", "/api/uploads", body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	m := decode(t, rec)
	id, token = m["id"].(string), m["manageToken"].(string)
	s.objects.Put("files/"+id, int64(decodeSize(t, body)))
	if rec := s.do("POST", "/api/uploads/"+id+"/complete", "", bearer(token)); rec.Code != http.StatusOK {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}
	return id, token
}

func decodeSize(t *testing.T, body string) float64 {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	return m["size"].(float64)
}

func TestFullFlow(t *testing.T) {
	s := newServer(t)

	rec := s.do("POST", "/api/uploads", `{"filename":"テスト.txt","size":5,"maxDownloads":1}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode(t, rec)
	id := created["id"].(string)
	token := created["manageToken"].(string)
	if !strings.HasPrefix(created["shareUrl"].(string), "https://okuru.test/s/") {
		t.Errorf("shareUrl = %v", created["shareUrl"])
	}
	s.objects.Put("files/"+id, 5)

	if rec := s.do("GET", "/api/files/"+id, "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("pending GET: %d", rec.Code)
	}
	if rec := s.do("POST", "/api/uploads/"+id+"/complete", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("complete without token: %d", rec.Code)
	}
	if rec := s.do("POST", "/api/uploads/"+id+"/complete", "", bearer(id+".bad")); rec.Code != http.StatusUnauthorized {
		t.Errorf("complete with bad token: %d", rec.Code)
	}
	rec = s.do("POST", "/api/uploads/"+id+"/complete", "", bearer(token))
	if rec.Code != http.StatusOK || decode(t, rec)["status"] != "active" {
		t.Fatalf("complete: %d %s", rec.Code, rec.Body)
	}

	rec = s.do("GET", "/api/files/"+id, "", nil)
	meta := decode(t, rec)
	if rec.Code != http.StatusOK || meta["filename"] != "テスト.txt" || meta["requiresPassword"] != false {
		t.Errorf("GET: %d %v", rec.Code, meta)
	}

	rec = s.do("POST", "/api/files/"+id+"/download", "", nil) // パスワードなしならボディは不要
	if rec.Code != http.StatusOK || decode(t, rec)["url"] == "" {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	rec = s.do("POST", "/api/files/"+id+"/download", "", nil)
	if rec.Code != http.StatusGone || errCode(t, rec) != "exhausted" {
		t.Errorf("2nd download: %d %s", rec.Code, rec.Body)
	}
}

func TestPasswordFlow(t *testing.T) {
	s := newServer(t)
	id, _ := s.upload(t, uploadBody("secret.pdf", 7, goodPassword))

	// メタデータは名前とサイズを隠す
	meta := decode(t, s.do("GET", "/api/files/"+id, "", nil))
	if meta["requiresPassword"] != true {
		t.Errorf("requiresPassword = %v", meta["requiresPassword"])
	}
	if _, ok := meta["filename"]; ok {
		t.Error("filename leaked for a password-protected file")
	}
	if _, ok := meta["size"]; ok {
		t.Error("size leaked for a password-protected file")
	}

	for name, body := range map[string]string{"no body": "", "empty password": `{"password":""}`, "wrong": pwBody(wrongPassword)} {
		rec := s.do("POST", "/api/files/"+id+"/download", body, nil)
		if rec.Code != http.StatusForbidden || errCode(t, rec) != "invalid_password" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	rec := s.do("POST", "/api/files/"+id+"/download", pwBody(goodPassword), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("correct password: %d %s", rec.Code, rec.Body)
	}
	if m := decode(t, rec); m["filename"] != "secret.pdf" || m["size"] != float64(7) {
		t.Errorf("download = %v", m)
	}
}

func TestLockedReturns423WithRetryAfter(t *testing.T) {
	s := newServer(t)
	id, _ := s.upload(t, uploadBody("secret.pdf", 7, goodPassword))

	var rec *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		rec = s.do("POST", "/api/files/"+id+"/download", pwBody(wrongPassword), nil)
	}
	if rec.Code != http.StatusLocked || errCode(t, rec) != "locked" {
		t.Fatalf("5th failure: %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Retry-After"); got != "900" {
		t.Errorf("Retry-After = %q, want 900", got)
	}
	e := decode(t, rec)["error"].(map[string]any)
	if e["retryAfter"] != float64(900) {
		t.Errorf("retryAfter = %v", e["retryAfter"])
	}
	// ロック中は正しいパスワードも拒否される
	rec = s.do("POST", "/api/files/"+id+"/download", pwBody(goodPassword), nil)
	if rec.Code != http.StatusLocked {
		t.Errorf("correct password while locked: %d", rec.Code)
	}
}

func TestManageAndRevoke(t *testing.T) {
	s := newServer(t)
	id, token := s.upload(t, fmt.Sprintf(`{"filename":"report.pdf","size":4,"maxDownloads":3,"password":%q}`, goodPassword))
	s.do("POST", "/api/files/"+id+"/download", pwBody(goodPassword), map[string]string{"User-Agent": "UA-Test/1"})

	// 認証
	if rec := s.do("GET", "/api/files/"+id+"/manage", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := s.do("GET", "/api/files/"+id+"/manage", "", bearer(id+".bad")); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", rec.Code)
	}

	rec := s.do("GET", "/api/files/"+id+"/manage", "", bearer(token))
	if rec.Code != http.StatusOK {
		t.Fatalf("manage: %d %s", rec.Code, rec.Body)
	}
	m := decode(t, rec)
	if m["filename"] != "report.pdf" || m["downloadCount"] != float64(1) || m["maxDownloads"] != float64(3) ||
		m["requiresPassword"] != true || m["status"] != "active" {
		t.Errorf("manage = %v", m)
	}
	events := m["events"].([]any)
	if len(events) != 3 {
		t.Fatalf("events = %v", events)
	}
	newest := events[0].(map[string]any)
	if newest["type"] != "download_issued" || newest["userAgent"] != "UA-Test/1" {
		t.Errorf("newest event = %v", newest)
	}
	if h, _ := newest["ipHash"].(string); len(h) != 16 || strings.Contains(h, "192.0.2") {
		t.Errorf("ipHash = %q (must be a 16-char hash, never the raw IP)", h)
	}

	// 失効
	if rec := s.do("DELETE", "/api/files/"+id, "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("revoke without token: %d", rec.Code)
	}
	if rec := s.do("DELETE", "/api/files/"+id, "", bearer(token)); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	if rec := s.do("DELETE", "/api/files/"+id, "", bearer(token)); rec.Code != http.StatusNoContent {
		t.Errorf("revoke is idempotent: %d", rec.Code)
	}
	if s.objects.Has("files/" + id) {
		t.Error("object not deleted")
	}
	if rec := s.do("GET", "/api/files/"+id, "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET after revoke: %d", rec.Code)
	}
	if rec := s.do("POST", "/api/files/"+id+"/download", pwBody(goodPassword), nil); rec.Code != http.StatusNotFound {
		t.Errorf("download after revoke: %d", rec.Code)
	}
}

func TestCreateWithNotifyTarget(t *testing.T) {
	s := newServer(t)
	if rec := s.do("POST", "/api/uploads", `{"filename":"a","size":1,"notifyTarget":"me@example.com"}`, nil); rec.Code != http.StatusCreated {
		t.Errorf("valid notifyTarget: %d %s", rec.Code, rec.Body)
	}
	if rec := s.do("POST", "/api/uploads", `{"filename":"a","size":1,"notifyTarget":"not-an-email"}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid notifyTarget: %d", rec.Code)
	}
}

func TestErrors(t *testing.T) {
	s := newServer(t)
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
		{"password too short", "POST", "/api/uploads", uploadBody("a", 1, "short"), 400, "invalid_request"},
		{"download bad json", "POST", "/api/files/x/download", "{", 400, "invalid_request"},
		{"manage unknown file", "GET", "/api/files/missing/manage", "", 401, "unauthorized"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := s.do(tt.method, tt.path, tt.body, nil)
			if rec.Code != tt.wantStatus || errCode(t, rec) != tt.wantCode {
				t.Errorf("got %d %q, want %d %q (%s)", rec.Code, errCode(t, rec), tt.wantStatus, tt.wantCode, rec.Body)
			}
		})
	}
}

func TestHeadersAndCORS(t *testing.T) {
	s := newServer(t)

	rec := s.do("GET", "/api/health", "", nil)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Request-Id") == "" {
		t.Errorf("headers = %v", rec.Header())
	}
	if rec2 := s.do("GET", "/api/health", "", nil); rec2.Header().Get("X-Request-Id") == rec.Header().Get("X-Request-Id") {
		t.Error("request IDs must be unique per request")
	}

	rec = s.do("OPTIONS", "/api/uploads", "", map[string]string{"Origin": "http://localhost:5173", "Access-Control-Request-Method": "POST"})
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "DELETE") {
		t.Errorf("preflight: %d %v", rec.Code, rec.Header())
	}
	rec = s.do("GET", "/api/health", "", map[string]string{"Origin": "https://evil.example"})
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("unexpected CORS header for a disallowed origin")
	}
}

// firstHash は、指定のヘッダーで 1 回ダウンロードし、履歴で最新の ipHash を返す。
func firstHash(t *testing.T, s *server, headers map[string]string) string {
	t.Helper()
	id, token := s.upload(t, `{"filename":"a.bin","size":1}`)
	s.do("POST", "/api/files/"+id+"/download", "", headers)
	m := decode(t, s.do("GET", "/api/files/"+id+"/manage", "", bearer(token)))
	return m["events"].([]any)[0].(map[string]any)["ipHash"].(string)
}

func TestClientIPHeader(t *testing.T) {
	viewer := func(addr string) map[string]string { return map[string]string{"CloudFront-Viewer-Address": addr} }

	// 未設定: ヘッダーは無視されるので、クライアントが自分のハッシュを選べない。
	s := newServer(t)
	if a, b := firstHash(t, s, viewer("203.0.113.9:1111")), firstHash(t, s, viewer("198.51.100.7:2222")); a != b {
		t.Errorf("header was honoured without configuration: %s vs %s", a, b)
	}

	// 設定あり: 閲覧者のアドレス(ポートなし)がハッシュを決める。
	s = newServerWith(t, handler.Options{ClientIPHeader: "CloudFront-Viewer-Address"})
	same1 := firstHash(t, s, viewer("203.0.113.9:1111"))
	same2 := firstHash(t, s, viewer("203.0.113.9:2222"))
	other := firstHash(t, s, viewer("[2001:db8::1]:3333"))
	if same1 != same2 {
		t.Errorf("the port changed the hash: %s vs %s", same1, same2)
	}
	if same1 == other {
		t.Error("different viewers produced the same hash")
	}
}
