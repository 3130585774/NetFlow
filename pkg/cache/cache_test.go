package cache

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/proto"
)

func TestMemoryCacheHeartbeatsAndExpiry(t *testing.T) {
	ctx := context.Background()
	c := NewMemory(40*time.Millisecond, time.Minute)
	if err := c.RecordHeartbeat(ctx, NodeHeartbeat{
		NodeID:            "node-1",
		Addr:              "127.0.0.1:19100",
		ActiveConnections: 7,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetNodeHeartbeats(ctx, []string{"node-1", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["node-1"].ActiveConnections != 7 {
		t.Fatalf("unexpected heartbeats: %+v", got)
	}
	time.Sleep(60 * time.Millisecond)
	got, err = c.GetNodeHeartbeats(ctx, []string{"node-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected heartbeat expired, got %+v", got)
	}
}

func TestMemoryCacheShortTermMetrics(t *testing.T) {
	ctx := context.Background()
	c := New(config.Redis{Enabled: false})
	if c.Enabled() {
		t.Fatal("expected memory cache when redis disabled")
	}
	if err := c.RecordTraffic(ctx, "node-1", []proto.TrafficReport{
		{TunnelID: "t1", RxBytes: 100, TxBytes: 250, ActiveConnections: 2},
		{TunnelID: "t2", RxBytes: 50, TxBytes: 75, ActiveConnections: 3},
	}); err != nil {
		t.Fatal(err)
	}
	list, err := c.ListShortTermMetrics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].RxBytes != 150 || list[0].TxBytes != 325 || list[0].ActiveConnections != 5 {
		t.Fatalf("unexpected short-term metrics: %+v", list)
	}
}

func TestMemoryCacheRateLimitAndPubSub(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewMemory(time.Second, time.Minute)

	for i := 0; i < 3; i++ {
		ok, err := c.AllowRate(ctx, "auth:1.2.3.4", 3, 50*time.Millisecond)
		if err != nil || !ok {
			t.Fatalf("request %d should be allowed: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, err := c.AllowRate(ctx, "auth:1.2.3.4", 3, 50*time.Millisecond); err != nil || ok {
		t.Fatalf("4th request should be rate-limited: ok=%v err=%v", ok, err)
	}
	time.Sleep(60 * time.Millisecond)
	if ok, err := c.AllowRate(ctx, "auth:1.2.3.4", 3, 50*time.Millisecond); err != nil || !ok {
		t.Fatalf("request after window reset should be allowed: ok=%v err=%v", ok, err)
	}

	ch, stop := c.SubscribeNodeEvents(ctx)
	defer stop()
	if err := c.PublishNodeEvent(ctx, NodeEvent{NodeID: "node-1", Reason: "tunnel.create"}); err != nil {
		t.Fatal(err)
	}
	select {
	case evt := <-ch:
		if evt.NodeID != "node-1" || evt.Reason != "tunnel.create" {
			t.Fatalf("unexpected event: %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for node event")
	}
}

func TestRedisCacheIntegration(t *testing.T) {
	addr := os.Getenv("NETFLOW_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("NETFLOW_TEST_REDIS_ADDR not set")
	}
	ctx := context.Background()
	c := New(config.Redis{
		Enabled:           true,
		Addr:              addr,
		KeyPrefix:         "netflow:test:" + time.Now().Format("150405.000") + ":",
		NodeTTLSeconds:    10,
		MetricsTTLSeconds: 60,
	})
	defer c.Close()

	if !c.Enabled() || !c.Healthy(ctx) {
		t.Fatalf("expected healthy redis at %s", addr)
	}
	if err := c.RecordHeartbeat(ctx, NodeHeartbeat{
		NodeID:            "redis-node-1",
		Addr:              "127.0.0.1:19100",
		RegionID:          "cn-east",
		Transport:         "quic",
		ActiveConnections: 4,
	}); err != nil {
		t.Fatalf("record heartbeat failed: %v", err)
	}
	hbs, err := c.GetNodeHeartbeats(ctx, []string{"redis-node-1", "missing"})
	if err != nil {
		t.Fatalf("get heartbeats failed: %v", err)
	}
	if len(hbs) != 1 || hbs["redis-node-1"].ActiveConnections != 4 || hbs["redis-node-1"].Transport != "quic" {
		t.Fatalf("unexpected redis heartbeat: %+v", hbs)
	}
	if err := c.RecordTraffic(ctx, "redis-node-1", []proto.TrafficReport{
		{TunnelID: "t1", RxBytes: 4096, TxBytes: 8192, ActiveConnections: 3},
	}); err != nil {
		t.Fatalf("record traffic failed: %v", err)
	}
	metrics, err := c.ListShortTermMetrics(ctx)
	if err != nil {
		t.Fatalf("list metrics failed: %v", err)
	}
	if len(metrics) != 1 || metrics[0].RxBytes != 4096 || metrics[0].TxBytes != 8192 || metrics[0].ActiveConnections != 3 {
		t.Fatalf("unexpected redis metrics: %+v", metrics)
	}

	// Verify distributed atomic rate limiter against real Redis.
	rlKey := "auth:test:" + time.Now().Format("150405.000000")
	for i := 0; i < 3; i++ {
		ok, err := c.AllowRate(ctx, rlKey, 3, 5*time.Second)
		if err != nil || !ok {
			t.Fatalf("redis rate limit %d failed: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, err := c.AllowRate(ctx, rlKey, 3, 5*time.Second); err != nil || ok {
		t.Fatalf("expected 4th redis rate limit hit to be blocked: ok=%v err=%v", ok, err)
	}

	// Verify Redis Pub/Sub node event delivery.
	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()
	ch, stop := c.SubscribeNodeEvents(subCtx)
	defer stop()
	time.Sleep(100 * time.Millisecond)
	if err := c.PublishNodeEvent(ctx, NodeEvent{NodeID: "redis-node-1", Reason: "acl.create"}); err != nil {
		t.Fatalf("publish node event failed: %v", err)
	}
	select {
	case evt := <-ch:
		if evt.NodeID != "redis-node-1" || evt.Reason != "acl.create" {
			t.Fatalf("unexpected redis pubsub event: %+v", evt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for redis pubsub event")
	}
}
