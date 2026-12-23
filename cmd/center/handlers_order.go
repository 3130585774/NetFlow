package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/payment"
	"github.com/3130585774/netflow/pkg/proto"
)

func (a *app) apiOrders(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		orders, err := a.store.ListOrders(r.Context(), &u)
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, orders)
	case http.MethodPost:
		var in proto.CreateOrderRequest
		if !decodeJSON(w, r, &in) {
			return
		}
		ord, err := a.store.CreateOrder(r.Context(), u, in, a.paymentCfg.CallbackBaseURL, a.paymentCfg.OrderTTLMinutes)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "order.create", ord.OrderID)
		writeOK(w, ord)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiOrderSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/orders/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
		if err := a.store.CancelOrder(r.Context(), u, parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "order.cancel", parts[0])
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiBilling(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	records, err := a.store.ListBillingRecords(r.Context(), &u)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, records)
}

func (a *app) apiPaymentWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	provider := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/payments/webhook/"), "/")
	if provider == "" || strings.Contains(provider, "/") {
		writeErr(w, "invalid payment provider", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody))
	if err != nil {
		writeErr(w, "read body failed", http.StatusBadRequest)
		return
	}
	if err := payment.VerifyWebhook(a.paymentCfg.WebhookSecret, r.Header.Get(payment.HeaderTimestamp), r.Header.Get(payment.HeaderSignature), body, time.Now().UTC()); err != nil {
		a.metrics.RecordPaymentWebhook(provider, "invalid_signature")
		writeErr(w, err.Error(), http.StatusUnauthorized)
		return
	}
	var evt proto.PaymentWebhookEvent
	if err := json.Unmarshal(body, &evt); err != nil {
		a.metrics.RecordPaymentWebhook(provider, "bad_json")
		writeErr(w, "bad json", http.StatusBadRequest)
		return
	}
	if a.store == nil {
		writeErr(w, "store unavailable", http.StatusServiceUnavailable)
		return
	}
	ord, duplicate, err := a.store.ApplyPaymentWebhook(r.Context(), provider, evt)
	if err != nil {
		a.metrics.RecordPaymentWebhook(provider, "error")
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	result := "ok"
	if duplicate {
		result = "duplicate"
	}
	a.metrics.RecordPaymentWebhook(provider, result)
	a.audit(r, proto.UserInfo{Username: "payment:" + provider, TenantID: ord.TenantID}, "payment.webhook."+evt.EventType, ord.OrderID)
	writeOK(w, map[string]any{
		"ok":        true,
		"duplicate": duplicate,
		"order":     ord,
	})
}
