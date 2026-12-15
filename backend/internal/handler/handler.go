// Package handler は、domain のサービスを HTTP で公開する(docs/api.md)。
// 素の net/http なので、Lambda アダプター配下でもローカルサーバーとしても動く。
package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"okuru/backend/internal/domain"
)

// Options は、HTTP 層の設定。
type Options struct {
	// AllowedOrigins lists the origins permitted by CORS (e.g. the Vite dev server).
	AllowedOrigins []string
}

type api struct {
	svc *domain.Service
	log *slog.Logger
}

// New builds the HTTP handler with request IDs, structured logging, security headers and CORS.
func New(svc *domain.Service, log *slog.Logger, opts Options) http.Handler {
	a := &api{svc: svc, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", a.health)
	mux.HandleFunc("POST /api/uploads", a.createUpload)
	mux.HandleFunc("POST /api/uploads/{id}/complete", a.completeUpload)
	mux.HandleFunc("GET /api/files/{id}", a.getFile)
	mux.HandleFunc("POST /api/files/{id}/download", a.download)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSONError(w, http.StatusNotFound, domain.KindNotFound, "not found")
	})

	origins := map[string]bool{}
	for _, o := range opts.AllowedOrigins {
		origins[o] = true
	}
	return requestID(logging(log, securityHeaders(cors(origins, mux))))
}

// --- handlers ------------------------------------------------------------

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

func (a *api) download(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	out, err := a.svc.IssueDownload(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	log(r).Info("download_issued", "event", "download_issued", "file_id", id)
	writeJSON(w, http.StatusOK, map[string]any{
		"url": out.URL, "filename": out.Filename, "size": out.Size, "expiresIn": out.ExpiresIn,
	})
}

// --- errors --------------------------------------------------------------

var statusByKind = map[domain.Kind]int{
	domain.KindInvalidRequest:  http.StatusBadRequest,
	domain.KindUnauthorized:    http.StatusUnauthorized,
	domain.KindNotFound:        http.StatusNotFound,
	domain.KindInvalidState:    http.StatusConflict,
	domain.KindExpired:         http.StatusGone,
	domain.KindExhausted:       http.StatusGone,
	domain.KindPayloadTooLarge: http.StatusRequestEntityTooLarge,
}

func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var de *domain.Error
	if errors.As(err, &de) {
		writeJSONError(w, statusByKind[de.Kind], de.Kind, de.Message)
		return
	}
	// Unexpected: log details, never leak them to the client.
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
	if err := dec.Decode(v); err != nil {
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
		id := newRequestID()
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), loggerKey, slog.Default().With("request_id", id))))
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

// logging attaches the configured logger (with request_id) and logs one line per request.
// The Authorization header and request bodies are never logged.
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
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
