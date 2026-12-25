package metrics

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// CenterMetrics exposes Prometheus metrics for the NetFlow control plane.
type CenterMetrics struct {
	registry        *prometheus.Registry
	httpRequests    *prometheus.CounterVec
	httpDuration    *prometheus.HistogramVec
	nodesGauge      *prometheus.GaugeVec
	tunnelsGauge    *prometheus.GaugeVec
	ordersGauge     *prometheus.GaugeVec
	trafficBytes    *prometheus.CounterVec
	paymentWebhooks *prometheus.CounterVec
	redisOps        *prometheus.CounterVec
	aclRulesGauge   prometheus.Gauge
	revenueGauge    prometheus.Gauge
}

func NewCenter() *CenterMetrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	m := &CenterMetrics{
		registry: reg,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_center_http_requests_total",
			Help: "Total HTTP requests served by NetFlow center.",
		}, []string{"method", "route", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "netflow_center_http_request_duration_seconds",
			Help:    "HTTP request duration in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		nodesGauge: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "netflow_center_nodes_total",
			Help: "Current number of nodes by status.",
		}, []string{"status"}),
		tunnelsGauge: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "netflow_center_tunnels_total",
			Help: "Current number of tunnels by status.",
		}, []string{"status"}),
		ordersGauge: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "netflow_center_orders_total",
			Help: "Current number of orders by status.",
		}, []string{"status"}),
		trafficBytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_center_reported_traffic_bytes_total",
			Help: "Cumulative tunnel traffic reported by nodes.",
		}, []string{"direction"}),
		paymentWebhooks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_center_payment_webhooks_total",
			Help: "Total payment webhook deliveries processed.",
		}, []string{"provider", "result"}),
		redisOps: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_center_redis_ops_total",
			Help: "Total Redis cache operations by type and outcome.",
		}, []string{"op", "result"}),
		aclRulesGauge: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "netflow_center_acl_rules_total",
			Help: "Total enabled ACL rules.",
		}),
		revenueGauge: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "netflow_center_revenue_cents_total",
			Help: "Total paid order revenue in cents.",
		}),
	}
	reg.MustRegister(
		m.httpRequests,
		m.httpDuration,
		m.nodesGauge,
		m.tunnelsGauge,
		m.ordersGauge,
		m.trafficBytes,
		m.paymentWebhooks,
		m.redisOps,
		m.aclRulesGauge,
		m.revenueGauge,
	)
	return m
}

func (m *CenterMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *CenterMetrics) Instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		route := normalizeRoute(r.URL.Path)
		m.httpRequests.WithLabelValues(r.Method, route, strconv.Itoa(sw.status)).Inc()
		m.httpDuration.WithLabelValues(r.Method, route).Observe(time.Since(start).Seconds())
	})
}

func (m *CenterMetrics) UpdateSummary(s proto.MetricsSummary) {
	m.nodesGauge.WithLabelValues("online").Set(float64(s.NodesOnline))
	m.nodesGauge.WithLabelValues("offline").Set(float64(s.NodesOffline))
	m.nodesGauge.WithLabelValues("disabled").Set(float64(s.NodesDisabled))
	m.tunnelsGauge.WithLabelValues("active").Set(float64(s.TunnelsActive))
	m.tunnelsGauge.WithLabelValues("closed").Set(float64(s.TunnelsClosed))
	m.tunnelsGauge.WithLabelValues("suspended").Set(float64(s.TunnelsSuspended))
	m.ordersGauge.WithLabelValues("pending").Set(float64(s.OrdersPending))
	m.ordersGauge.WithLabelValues("paid").Set(float64(s.OrdersPaid))
	m.aclRulesGauge.Set(float64(s.ACLRulesCount))
	m.revenueGauge.Set(float64(s.RevenueCents))
}

func (m *CenterMetrics) RecordTraffic(rx, tx int64) {
	if rx > 0 {
		m.trafficBytes.WithLabelValues("rx").Add(float64(rx))
	}
	if tx > 0 {
		m.trafficBytes.WithLabelValues("tx").Add(float64(tx))
	}
}

func (m *CenterMetrics) RecordPaymentWebhook(provider, result string) {
	m.paymentWebhooks.WithLabelValues(provider, result).Inc()
}

func (m *CenterMetrics) RecordRedisOp(op string, err error) {
	res := "ok"
	if err != nil {
		res = "error"
	}
	m.redisOps.WithLabelValues(op, res).Inc()
}

// NodeMetrics exposes Prometheus metrics for the NetFlow data-plane node.
type NodeMetrics struct {
	registry        *prometheus.Registry
	activeTunnels   prometheus.Gauge
	activeConns     *prometheus.GaugeVec
	standbyPool     *prometheus.GaugeVec
	trafficBytes    *prometheus.CounterVec
	aclDenied       *prometheus.CounterVec
	authFailures    *prometheus.CounterVec
	transportErrors *prometheus.CounterVec
}

func NewNode() *NodeMetrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	m := &NodeMetrics{
		registry: reg,
		activeTunnels: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "netflow_node_active_tunnels",
			Help: "Active public tunnel listeners running on this node.",
		}),
		activeConns: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "netflow_node_active_connections",
			Help: "Current active public connections/sessions per tunnel.",
		}, []string{"tunnel_id", "protocol"}),
		standbyPool: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "netflow_node_standby_pool_size",
			Help: "Standby client connections waiting per tunnel.",
		}, []string{"tunnel_id"}),
		trafficBytes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_node_traffic_bytes_total",
			Help: "Total bytes forwarded by this node.",
		}, []string{"tunnel_id", "direction"}),
		aclDenied: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_node_acl_denied_total",
			Help: "Public connections or packets blocked by ACL rules.",
		}, []string{"tunnel_id", "protocol"}),
		authFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_node_auth_failures_total",
			Help: "Failed client mutual authentication handshakes.",
		}, []string{"reason"}),
		transportErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "netflow_node_transport_errors_total",
			Help: "Transport listener/accept errors.",
		}, []string{"transport"}),
	}
	reg.MustRegister(
		m.activeTunnels,
		m.activeConns,
		m.standbyPool,
		m.trafficBytes,
		m.aclDenied,
		m.authFailures,
		m.transportErrors,
	)
	return m
}

func (m *NodeMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *NodeMetrics) SetActiveTunnels(n int) {
	m.activeTunnels.Set(float64(n))
}

func (m *NodeMetrics) IncActiveConn(tunnelID, protocol string) {
	m.activeConns.WithLabelValues(tunnelID, protocol).Inc()
}

func (m *NodeMetrics) DecActiveConn(tunnelID, protocol string) {
	m.activeConns.WithLabelValues(tunnelID, protocol).Dec()
}

func (m *NodeMetrics) SetStandbyPool(tunnelID string, n int) {
	m.standbyPool.WithLabelValues(tunnelID).Set(float64(n))
}

func (m *NodeMetrics) AddTraffic(tunnelID string, rx, tx int64) {
	if rx > 0 {
		m.trafficBytes.WithLabelValues(tunnelID, "rx").Add(float64(rx))
	}
	if tx > 0 {
		m.trafficBytes.WithLabelValues(tunnelID, "tx").Add(float64(tx))
	}
}

func (m *NodeMetrics) IncACLDenied(tunnelID, protocol string) {
	m.aclDenied.WithLabelValues(tunnelID, protocol).Inc()
}

func (m *NodeMetrics) IncAuthFailure(reason string) {
	if reason == "" {
		reason = "unknown"
	}
	m.authFailures.WithLabelValues(reason).Inc()
}

func (m *NodeMetrics) IncTransportError(tr string) {
	m.transportErrors.WithLabelValues(tr).Inc()
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func normalizeRoute(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/nodes/"):
		if strings.HasSuffix(path, "/events") {
			return "/api/nodes/:id/events"
		}
		if strings.HasSuffix(path, "/tunnels") {
			return "/api/nodes/:id/tunnels"
		}
		if strings.HasSuffix(path, "/traffic") {
			return "/api/nodes/:id/traffic"
		}
		return "/api/nodes/:id"
	case strings.HasPrefix(path, "/api/admin/users/"):
		return "/api/admin/users/:id"
	case strings.HasPrefix(path, "/api/admin/nodes/"):
		return "/api/admin/nodes/:id"
	case strings.HasPrefix(path, "/api/admin/tunnels/"):
		return "/api/admin/tunnels/:id"
	case strings.HasPrefix(path, "/api/tunnels/"):
		return "/api/tunnels/:id"
	case strings.HasPrefix(path, "/api/orders/"):
		return "/api/orders/:id"
	case strings.HasPrefix(path, "/api/acl/rules/"):
		return "/api/acl/rules/:id"
	case strings.HasPrefix(path, "/api/admin/acl/rules/"):
		return "/api/admin/acl/rules/:id"
	case strings.HasPrefix(path, "/api/payments/webhook/"):
		return "/api/payments/webhook/:provider"
	case strings.HasPrefix(path, "/public/"), strings.HasPrefix(path, "/app/"), strings.HasPrefix(path, "/admin/"):
		return "/web"
	default:
		return path
	}
}
