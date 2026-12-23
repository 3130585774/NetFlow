package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/3130585774/netflow/pkg/proto"
)

func TestCenterMetricsExposition(t *testing.T) {
	m := NewCenter()
	m.UpdateSummary(proto.MetricsSummary{NodesOnline: 3, TunnelsActive: 5, OrdersPaid: 2, RevenueCents: 9900, ACLRulesCount: 4})
	m.RecordTraffic(1024, 2048)
	m.RecordPaymentWebhook("stripe", "ok")
	m.RecordRedisOp("heartbeat", nil)

	h := m.Instrument(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/nodes/n1/tunnels", nil))

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`netflow_center_http_requests_total{method="GET",route="/api/nodes/:id/tunnels",status="200"} 1`,
		`netflow_center_nodes_total{status="online"} 3`,
		`netflow_center_revenue_cents_total 9900`,
		`netflow_center_payment_webhooks_total{provider="stripe",result="ok"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing metric %q in output:\n%s", want, body)
		}
	}
}

func TestNodeMetricsExposition(t *testing.T) {
	m := NewNode()
	m.SetActiveTunnels(2)
	m.IncActiveConn("tun-1", "tcp")
	m.IncACLDenied("tun-1", "tcp")
	m.IncAuthFailure("invalid_signature")
	m.AddTraffic("tun-1", 512, 1024)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`netflow_node_active_tunnels 2`,
		`netflow_node_acl_denied_total{protocol="tcp",tunnel_id="tun-1"} 1`,
		`netflow_node_auth_failures_total{reason="invalid_signature"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing node metric %q in output:\n%s", want, body)
		}
	}
}
