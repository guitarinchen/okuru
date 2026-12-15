// Package handler は、domain のサービスを HTTP で公開する(docs/api.md)。
// 素の net/http なので、Lambda アダプター配下でもローカルサーバーとしても動く。
package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"okuru/backend/internal/domain"
)

// Options は、HTTP 層の設定。
type Options struct {
	// AllowedOrigins は、CORS で許可するオリジンの一覧(例: Vite 開発サーバー)。
	AllowedOrigins []string
	// ClientIPHeader は、信頼できるプロキシが閲覧者の "ip:port" を入れるヘッダー名。
	// 例: CloudFront-Viewer-Address。空なら接続元アドレスだけを使う。
	// すべてのリクエストがそのプロキシを通る場合以外は設定しないこと。通らないと
	// ヘッダーをクライアントが操作できる(影響は履歴に残るハッシュ化 IP に限られる)。
	ClientIPHeader string
}

type api struct {
	svc *domain.Service
}

// New は、リクエスト ID、構造化ログ、セキュリティヘッダー、CORS を備えた HTTP ハンドラーを作る。
func New(svc *domain.Service, log *slog.Logger, opts Options) http.Handler {
	a := &api{svc: svc}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", a.health)
	mux.HandleFunc("POST /api/uploads", a.createUpload)
	mux.HandleFunc("POST /api/uploads/{id}/complete", a.completeUpload)
	mux.HandleFunc("GET /api/files/{id}", a.getFile)
	mux.HandleFunc("POST /api/files/{id}/download", a.download)
	mux.HandleFunc("GET /api/files/{id}/manage", a.manage)
	mux.HandleFunc("DELETE /api/files/{id}", a.revoke)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSONError(w, http.StatusNotFound, domain.KindNotFound, "not found")
	})

	origins := map[string]bool{}
	for _, o := range opts.AllowedOrigins {
		origins[o] = true
	}
	return requestID(logging(log, securityHeaders(cors(origins, requestMeta(opts.ClientIPHeader, mux)))))
}

// --- ハンドラー ------------------------------------------------------------

func (a *api) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type createUploadRequest struct {
	Filename     string `json:"filename"`
	Size         int64  `json:"size"`
	ContentType  string `json:"contentType"`
	ExpiresIn    *int64 `json:"expiresIn"`
	MaxDownloads *int64 `json:"maxDownloads"`
	Password     string `json:"password"`
	NotifyTarget string `json:"notifyTarget"`
}

func (a *api) createUpload(w http.ResponseWriter, r *http.Request) {
	var req createUploadRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	out, err := a.svc.CreateUpload(r.Context(), domain.UploadInput(req))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	log(r).Info("upload_created", "event", "upload_created", "file_id", out.ID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":          out.ID,
		"shareUrl":    out.ShareURL,
		"manageToken": out.ManageToken,
		"manageUrl":   out.ManageURL,
		"upload": map[string]any{
			"method":    out.Upload.Method,
			"url":       out.Upload.URL,
			"headers":   out.Upload.Headers,
			"expiresIn": out.Upload.ExpiresIn,
		},
	})
}

func (a *api) completeUpload(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, domain.KindUnauthorized, "manage token required")
		return
	}
	id := r.PathValue("id")
	out, err := a.svc.CompleteUpload(r.Context(), id, token)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	log(r).Info("upload_completed", "event", "upload_completed", "file_id", id)
	writeJSON(w, http.StatusOK, map[string]any{
		"id": out.ID, "status": out.Status, "expiresAt": isoTime(out.ExpiresAt),
	})
}

func (a *api) getFile(w http.ResponseWriter, r *http.Request) {
	info, err := a.svc.GetFile(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	body := map[string]any{
		"id":               info.ID,
		"requiresPassword": info.RequiresPassword,
		"expiresAt":        isoTime(info.ExpiresAt),
	}
	if !info.RequiresPassword { // パスワード付きファイルは名前とサイズを隠す
		body["filename"] = info.Filename
		body["size"] = info.Size
	}
	writeJSON(w, http.StatusOK, body)
}

type downloadRequest struct {
	Password string `json:"password"`
}

func (a *api) download(w http.ResponseWriter, r *http.Request) {
	var req downloadRequest
	// ボディは任意(パスワードなしのファイルでは不要)。
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &req) {
			return
		}
	}
	id := r.PathValue("id")
	out, err := a.svc.IssueDownload(r.Context(), id, req.Password)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	log(r).Info("download_issued", "event", "download_issued", "file_id", id)
	writeJSON(w, http.StatusOK, map[string]any{
		"url": out.URL, "filename": out.Filename, "size": out.Size, "expiresIn": out.ExpiresIn,
	})
}

func (a *api) manage(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, domain.KindUnauthorized, "manage token required")
		return
	}
	out, err := a.svc.GetManage(r.Context(), r.PathValue("id"), token)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	events := make([]map[string]any, 0, len(out.Events))
	for _, e := range out.Events {
		item := map[string]any{"type": e.Type, "at": e.At.UTC().Format(time.RFC3339)}
		if e.IPHash != "" {
			item["ipHash"] = e.IPHash
		}
		if e.UserAgent != "" {
			item["userAgent"] = e.UserAgent
		}
		events = append(events, item)
	}
	body := map[string]any{
		"id":               out.ID,
		"status":           out.Status,
		"filename":         out.Filename,
		"size":             out.Size,
		"expiresAt":        isoTime(out.ExpiresAt),
		"downloadCount":    out.DownloadCount,
		"requiresPassword": out.RequiresPassword,
		"events":           events,
	}
	if out.MaxDownloads != nil {
		body["maxDownloads"] = *out.MaxDownloads
	}
	if out.SHA256 != "" {
		body["sha256"] = out.SHA256
	}
	if out.DeletedReason != "" {
		body["deletedReason"] = out.DeletedReason
	}
	writeJSON(w, http.StatusOK, body)
}

func (a *api) revoke(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, domain.KindUnauthorized, "manage token required")
		return
	}
	id := r.PathValue("id")
	if err := a.svc.Revoke(r.Context(), id, token); err != nil {
		a.fail(w, r, err)
		return
	}
	log(r).Info("file_deleted", "event", "file_deleted", "file_id", id, "reason", domain.ReasonRevoked)
	w.WriteHeader(http.StatusNoContent)
}

// --- エラー --------------------------------------------------------------

var statusByKind = map[domain.Kind]int{
	domain.KindInvalidRequest:  http.StatusBadRequest,
	domain.KindUnauthorized:    http.StatusUnauthorized,
	domain.KindInvalidPassword: http.StatusForbidden,
	domain.KindNotFound:        http.StatusNotFound,
	domain.KindInvalidState:    http.StatusConflict,
	domain.KindExpired:         http.StatusGone,
	domain.KindExhausted:       http.StatusGone,
	domain.KindPayloadTooLarge: http.StatusRequestEntityTooLarge,
	domain.KindLocked:          http.StatusLocked,
}

func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var de *domain.Error
	if errors.As(err, &de) {
		status, ok := statusByKind[de.Kind]
		if !ok {
			status = http.StatusInternalServerError
		}
		if de.Kind == domain.KindLocked {
			w.Header().Set("Retry-After", strconv.FormatInt(de.RetryAfter, 10))
			writeJSON(w, status, map[string]any{"error": map[string]any{
				"code": de.Kind, "message": de.Message, "retryAfter": de.RetryAfter,
			}})
			return
		}
		writeJSONError(w, status, de.Kind, de.Message)
		return
	}
	// 想定外のエラー: 詳細はログに出し、クライアントには漏らさない。
	log(r).Error("internal error", "error", err.Error())
	writeJSONError(w, http.StatusInternalServerError, domain.KindInternal, "internal server error")
}

func writeJSONError(w http.ResponseWriter, status int, kind domain.Kind, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": string(kind), "message": msg}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, domain.KindInvalidRequest, "invalid JSON body")
		return false
	}
	return true
}

func bearerToken(r *http.Request) (string, bool) {
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}

func isoTime(epoch int64) string { return time.Unix(epoch, 0).UTC().Format(time.RFC3339) }

// --- ミドルウェア ----------------------------------------------------------

type ctxKey int

const loggerKey ctxKey = 0

// log は、リクエスト単位のロガーを返す(request_id を持つ)。
func log(r *http.Request) *slog.Logger {
	if l, ok := r.Context().Value(loggerKey).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", newRequestID())
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// logging は、request_id を持つロガーを付与し、リクエストごとに 1 行ログを出す。
// Authorization ヘッダー(管理トークン)、リクエストボディ(パスワード)、クエリ文字列は
// 決してログに出さない。管理トークンはヘッダーでのみ送られ、パスには入らない。
func logging(base *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l := base.With("request_id", w.Header().Get("X-Request-Id"))
		r = r.WithContext(context.WithValue(r.Context(), loggerKey, l))
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		l.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"duration_ms", time.Since(start).Milliseconds())
	})
}

// requestMeta は、呼び出し元の IP とユーザーエージェントを domain に渡す(ハッシュ化した履歴専用)。
// X-Forwarded-For はクライアントが操作できるので無視する。既定では接続元アドレスだけを使う
// (API Gateway 配下では Lambda アダプターが RemoteAddr に実際の送信元 IP を設定する)。
// CloudFront 配下では、Options.ClientIPHeader が閲覧者のアドレスを運ぶヘッダーを指定する。
func requestMeta(headerName string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addr := r.RemoteAddr
		if headerName != "" {
			if v := r.Header.Get(headerName); v != "" {
				addr = v
			}
		}
		ip, _, err := net.SplitHostPort(addr)
		if err != nil {
			ip = addr
		}
		ctx := domain.WithRequestMeta(r.Context(), domain.RequestMeta{IP: ip, UserAgent: r.UserAgent()})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func cors(allowed map[string]bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && allowed[origin] {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
				h.Set("Access-Control-Expose-Headers", "Retry-After, X-Request-Id")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			h.Set("Access-Control-Expose-Headers", "Retry-After, X-Request-Id")
		}
		next.ServeHTTP(w, r)
	})
}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
