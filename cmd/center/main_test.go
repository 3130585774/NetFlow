package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/payment"
	"github.com/3130585774/netflow/pkg/ratelimit"
)

func TestCenterMetricsAndTokenGuard(t *testing.T) {
	a := &app{
		metrics:      metrics.NewCenter(),
		metricsToken: "metrics-secret",
	}
	h := a.handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without metrics token, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer metrics-secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "netflow_center_http_requests_total") {
		t.Fatalf("unexpected metrics response: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestPaymentWebhookRejectsUnsignedRequests(t *testing.T) {
	a := &app{
		metrics:    metrics.NewCenter(),
		paymentCfg: config.Payment{WebhookSecret: "whsec_test"},
	}
	h := a.handler()

	body := []byte(`{"event_id":"e1","event_type":"payment.succeeded","order_id":"ord_1"}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/payments/webhook/stripe", bytes.NewReader(body)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing signature, got %d", rec.Code)
	}

	ts := time.Now().UTC().Unix()
	req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/stripe", bytes.NewReader(body))
	req.Header.Set(payment.HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(payment.HeaderSignature, payment.SignWebhook("whsec_test", ts, body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected signature verification to pass and hit 503 store check, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthRateLimiterAndBodySizeCap(t *testing.T) {
	a := &app{
		metrics:     metrics.NewCenter(),
		authLimiter: ratelimit.NewKeyed(0.1, 2, time.Minute),
	}
	h := a.handler()

	// Oversized JSON body (> 1 MiB) should be rejected with 413 even when streamed.
	big := append([]byte(`{"username":"`), bytes.Repeat([]byte("a"), maxJSONBody+128)...)
	big = append(big, []byte(`"}`)...)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(big))
	req.ContentLength = -1 // simulate chunked transfer to exercise MaxBytesReader
	req.RemoteAddr = "10.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", rec.Code)
	}

	// Second request consumes remaining burst (hits 503 because store is nil).
	req2 := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader([]byte(`{"username":"a","password":"b"}`)))
	req2.RemoteAddr = "10.0.0.1:1234"
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on second request, got %d", rec2.Code)
	}

	// Third immediate request from same IP should be rate-limited (429).
	req3 := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader([]byte(`{"username":"a","password":"b"}`)))
	req3.RemoteAddr = "10.0.0.1:1234"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after exceeding auth burst, got %d", rec3.Code)
	}
}

func TestRecoverMiddlewareHandlesPanic(t *testing.T) {
	a := &app{}
	h := a.recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on recovered panic, got %d", rec.Code)
	}
}

func TestUnauthenticatedAdminAssetReturns404(t *testing.T) {
	a := &app{metrics: metrics.NewCenter()}
	rec := httptest.NewRecorder()
	a.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/assets/index.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unauthenticated admin bundle asset, got %d", rec.Code)
	}
}
