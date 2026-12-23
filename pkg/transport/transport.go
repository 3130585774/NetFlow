package transport

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
)

type ForwardRequest struct {
	ListenAddr string
	TargetAddr string
}

// Transport is the legacy direct-forwarding interface kept for compatibility.
type Transport interface {
	Name() string
	Serve(ctx context.Context, req ForwardRequest) error
}

// Listener accepts multiplexed or raw tunnel stream connections from clients.
type Listener interface {
	Accept(ctx context.Context) (net.Conn, error)
	Addr() net.Addr
	Close() error
}

// Plugin defines a pluggable data-plane carrier between client and node
// (for example: tcp, https, quic).
type Plugin interface {
	Name() string
	Listen(ctx context.Context, addr string, tlsCfg *tls.Config) (Listener, error)
	Dial(ctx context.Context, addr string, tlsCfg *tls.Config) (net.Conn, error)
}

var (
	registryMu sync.RWMutex
	plugins    = map[string]Plugin{}
)

func Register(p Plugin) {
	if p == nil {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	plugins[strings.ToLower(strings.TrimSpace(p.Name()))] = p
}

func Get(name string) (Plugin, error) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		key = "tcp"
	}
	p, ok := plugins[key]
	if !ok {
		return nil, fmt.Errorf("transport plugin %q not registered", key)
	}
	return p, nil
}

func Names() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(plugins))
	for k := range plugins {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
