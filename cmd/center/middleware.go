package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/store"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

// Flush forwards http.Flusher so SSE streams continue to flush cleanly.
func (sr *statusRecorder) Flush() {
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.NewResponseController reach the underlying ResponseWriter.
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (a *app) requestLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if reqID == "" {
			reqID = newRequestID()
		}
		w.Header().Set("X-Request-ID", reqID)
		start := time.Now()
		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sr, r)
		if a.log != nil && strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasSuffix(r.URL.Path, "/events") {
			a.log.Info("http request",
				"request_id", reqID,
				"method", r.Method,
				"path", r.URL.Path,
				"status", sr.status,
				"duration_ms", time.Since(start).Milliseconds(),
				"remote_ip", clientIP(r),
			)
		}
	})
}

func (a *app) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && isMutatingMethod(r.Method) {
			// Bearer-authenticated CLI/node callers and public auth/webhook endpoints
			// do not rely on browser cookies.
			hasBearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !hasBearer && !isCSRFExemptPath(r.URL.Path) {
				if c, err := r.Cookie("nf_token"); err == nil && c.Value != "" {
					if r.Header.Get("X-Requested-With") != "NetFlow" {
						writeErr(w, "missing CSRF header", http.StatusForbidden)
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	default:
		return false
	}
}

func isCSRFExemptPath(path string) bool {
	return path == "/api/auth/login" ||
		path == "/api/auth/register" ||
		path == "/api/nodes/register" ||
		strings.HasPrefix(path, "/api/payments/webhook/")
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (a *app) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if a.log != nil {
					a.log.Error("http panic recovered",
						"method", r.Method,
						"path", r.URL.Path,
						"panic", fmt.Sprint(rec),
					)
				}
				writeErr(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (a *app) allowAuthRequest(w http.ResponseWriter, r *http.Request) bool {
	ip := clientIP(r)
	if host, _, err := net.SplitHostPort(ip); err == nil && host != "" {
		ip = host
	}
	// When Redis is enabled, share rate-limit counters across all Center replicas.
	if a.cache != nil && a.cache.Enabled() {
		allowed, err := a.cache.AllowRate(r.Context(), "auth:"+ip, 15, 10*time.Second)
		if a.metrics != nil {
			a.metrics.RecordRedisOp("ratelimit", err)
		}
		if err == nil {
			if !allowed {
				writeErr(w, "too many requests, please retry shortly", http.StatusTooManyRequests)
				return false
			}
			return true
		}
	}
	if a.authLimiter == nil {
		return true
	}
	if !a.authLimiter.Allow(ip) {
		writeErr(w, "too many requests, please retry shortly", http.StatusTooManyRequests)
		return false
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.ContentLength > maxJSONBody {
		writeErr(w, "request body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErr(w, "request body too large", http.StatusRequestEntityTooLarge)
			return false
		}
		writeErr(w, "bad json", http.StatusBadRequest)
		return false
	}
	return true
}

func (a *app) userFromRequest(r *http.Request) (proto.UserInfo, bool) {
	if a.store == nil {
		return proto.UserInfo{}, false
	}
	token := tokenFromRequest(r)
	if token == "" {
		return proto.UserInfo{}, false
	}
	u, err := a.store.UserByToken(r.Context(), token)
	return u, err == nil
}

func (a *app) requireUser(w http.ResponseWriter, r *http.Request) (proto.UserInfo, bool) {
	u, ok := a.userFromRequest(r)
	if !ok {
		writeErr(w, "unauthorized", http.StatusUnauthorized)
	}
	return u, ok
}

func (a *app) requireAdmin(w http.ResponseWriter, r *http.Request) (proto.UserInfo, bool) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return u, false
	}
	if u.Role != store.RoleAdmin {
		writeErr(w, "forbidden", http.StatusForbidden)
		return u, false
	}
	return u, true
}

func (a *app) requireNode(w http.ResponseWriter, r *http.Request, nodeID string) bool {
	if a.store == nil {
		writeErr(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	token := tokenFromRequest(r)
	if token == "" || !a.store.NodeTokenValid(r.Context(), nodeID, token) {
		writeErr(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func tokenFromRequest(r *http.Request) string {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		if c, err := r.Cookie("nf_token"); err == nil {
			token = c.Value
		}
	}
	return token
}

func (a *app) audit(r *http.Request, actor proto.UserInfo, action, target string) {
	if a.store == nil {
		return
	}
	_ = a.store.AddAuditLog(r.Context(), proto.AuditLogInfo{
		TenantID:  actor.TenantID,
		ActorID:   actor.UserID,
		ActorName: actor.Username,
		Action:    action,
		Target:    target,
		IP:        clientIP(r),
		UserAgent: r.UserAgent(),
	})
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	if v := r.Header.Get("X-Real-IP"); v != "" {
		return v
	}
	return r.RemoteAddr
}

func writeOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, msg string, code int) {
	w.WriteHeader(code)
	writeOK(w, proto.APIResponse{OK: false, Error: msg})
}

func redactDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn
	}
	if username := u.User.Username(); username != "" {
		u.User = url.UserPassword(username, "xxxxx")
	}
	return u.String()
}

func (a *app) String() string { return fmt.Sprintf("%p", a) }
