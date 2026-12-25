package main

import (
	"net/http"

	"github.com/3130585774/netflow/pkg/proto"
)

func (a *app) healthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) readyz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.store == nil {
		writeErr(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := a.store.Ping(r.Context()); err != nil {
		writeErr(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) serveMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.metricsToken != "" && tokenFromRequest(r) != a.metricsToken {
		writeErr(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if a.store != nil {
		if sum, err := a.store.MetricsSummary(r.Context(), a.cache); err == nil {
			a.metrics.UpdateSummary(sum)
		}
	}
	a.metrics.Handler().ServeHTTP(w, r)
}

func (a *app) apiLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !a.allowAuthRequest(w, r) {
		return
	}
	var in proto.LoginRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if a.store == nil {
		writeErr(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	out, err := a.store.LoginWithMeta(r.Context(), in.Username, in.Password, clientIP(r), r.UserAgent())
	if err != nil {
		writeErr(w, err.Error(), http.StatusUnauthorized)
		return
	}
	a.audit(r, out.User, "auth.login", out.User.UserID)
	http.SetCookie(w, &http.Cookie{
		Name:     "nf_token",
		Value:    out.Token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	writeOK(w, out)
}

func (a *app) apiLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	if token := tokenFromRequest(r); token != "" {
		_ = a.store.RevokeToken(r.Context(), token)
	}
	a.audit(r, u, "auth.logout", u.UserID)
	http.SetCookie(w, &http.Cookie{
		Name:     "nf_token",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) apiRegisterUser(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !a.allowAuthRequest(w, r) {
		return
	}
	var in proto.RegisterUserRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Username == "" || in.Password == "" {
		writeErr(w, "username and password are required", http.StatusBadRequest)
		return
	}
	if a.store == nil {
		writeErr(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	u, err := a.store.RegisterUser(r.Context(), in.Username, in.Password)
	if err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.audit(r, u, "auth.register", u.UserID)
	writeOK(w, u)
}

func (a *app) apiMe(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	writeOK(w, u)
}

func (a *app) apiSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	sessions, err := a.store.ListSessions(r.Context(), u.UserID)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, sessions)
}

func (a *app) apiPlans(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	plans, err := a.store.ListPlans(r.Context())
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, plans)
}

func (a *app) apiRedeemCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !a.allowAuthRequest(w, r) {
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var in proto.RedeemCardRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	entitlement, err := a.store.RedeemCard(r.Context(), u, in.Code)
	if err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.audit(r, u, "card.redeem", in.Code)
	writeOK(w, entitlement)
}
