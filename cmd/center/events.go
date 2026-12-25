package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
)

// nodeEventHub fans out real-time tunnel/ACL invalidation events to connected
// node SSE streams, optionally bridged across multiple Center replicas via
// cache.NodeCache Pub/Sub (Redis or in-process memory).
type nodeEventHub struct {
	mu   sync.RWMutex
	subs map[string]map[chan cache.NodeEvent]struct{}
}

func newNodeEventHub() *nodeEventHub {
	return &nodeEventHub{
		subs: map[string]map[chan cache.NodeEvent]struct{}{},
	}
}

func (h *nodeEventHub) Subscribe(nodeID string) (<-chan cache.NodeEvent, func()) {
	ch := make(chan cache.NodeEvent, 16)
	h.mu.Lock()
	if h.subs[nodeID] == nil {
		h.subs[nodeID] = map[chan cache.NodeEvent]struct{}{}
	}
	h.subs[nodeID][ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if m := h.subs[nodeID]; m != nil {
				delete(m, ch)
				if len(m) == 0 {
					delete(h.subs, nodeID)
				}
			}
			h.mu.Unlock()
			close(ch)
		})
	}
	return ch, unsub
}

func (h *nodeEventHub) Dispatch(evt cache.NodeEvent) {
	if h == nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if evt.NodeID == "" || evt.NodeID == "*" {
		for _, m := range h.subs {
			for ch := range m {
				select {
				case ch <- evt:
				default:
				}
			}
		}
		return
	}
	for ch := range h.subs[evt.NodeID] {
		select {
		case ch <- evt:
		default:
		}
	}
}

// Run subscribes to distributed node change events from c and dispatches them
// to locally connected SSE node streams until ctx is canceled.
func (h *nodeEventHub) Run(ctx context.Context, c cache.NodeCache) {
	if h == nil || c == nil {
		return
	}
	ch, stop := c.SubscribeNodeEvents(ctx)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			h.Dispatch(evt)
		}
	}
}

func (a *app) notifyNode(ctx context.Context, nodeID, reason string) {
	if nodeID == "" {
		nodeID = "*"
	}
	evt := cache.NodeEvent{NodeID: nodeID, Reason: reason}
	if a.cache != nil {
		err := a.cache.PublishNodeEvent(ctx, evt)
		if a.metrics != nil && a.cache.Enabled() {
			a.metrics.RecordRedisOp("pubsub", err)
		}
		// When running in-process without a started hub Run loop (e.g. unit tests),
		// MemoryCache.PublishNodeEvent already delivers to hub if hub.Run is active;
		// if cache is nil or publish errored, also dispatch directly locally.
		if err != nil && a.events != nil {
			a.events.Dispatch(evt)
		}
		return
	}
	if a.events != nil {
		a.events.Dispatch(evt)
	}
}

func (a *app) apiNodeEvents(w http.ResponseWriter, r *http.Request, nodeID string) {
	if !a.requireNode(w, r, nodeID) {
		return
	}
	if a.events == nil {
		writeErr(w, "event stream unavailable", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// Clear http.Server.WriteTimeout for this long-lived SSE response.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch, unsub := a.events.Subscribe(nodeID)
	defer unsub()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			payload, _ := json.Marshal(evt)
			if _, err := fmt.Fprintf(w, "event: sync\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
