package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/store"
)

func (a *app) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if a.log != nil {
					a.log.Printf("panic on %s %s: %v", r.Method, r.URL.Path, rec)
				}
				writeErr(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (a *app) allowAuthRequest(w http.ResponseWriter, r *http.Request) bool {
	if a.authLimiter == nil {
		return true
	}
	ip := clientIP(r)
	if host, _, err := net.SplitHostPort(ip); err == nil && host != "" {
		ip = host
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
