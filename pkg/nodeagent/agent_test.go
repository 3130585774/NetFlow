package nodeagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentRegisterAndHeartbeat(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/nodes/register" {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	a := &Agent{CenterURL: ts.URL, NodeID: "n1", NodeAddr: "1.1.1.1", Token: "t", Interval: 20 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Millisecond)
	defer cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatalf("run err: %v", err)
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatalf("expected >=2 register calls, got %d", calls)
	}
}
