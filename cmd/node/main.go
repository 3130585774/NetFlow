package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/metrics"
	"github.com/3130585774/netflow/pkg/nodeagent"
	"github.com/3130585774/netflow/pkg/transport"
	_ "github.com/3130585774/netflow/pkg/transport/https"
	_ "github.com/3130585774/netflow/pkg/transport/quic"
	_ "github.com/3130585774/netflow/pkg/transport/tcp"
)

func main() {
	log := logx.New("node")
	configPath := flag.String("config", "config.yaml", "config file")
	flag.Parse()
	cfg, err := config.LoadNode(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	if err := cfg.ValidateProductionSecrets(); err != nil {
		log.Fatal(err)
	}
	node := cfg.Node
	log = log.With("node_id", node.NodeID, "region", node.Region)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	nodeMetrics := metrics.NewNode()
	if node.MetricsListen != "" {
		go serveNodeMetrics(ctx, log, node.MetricsListen, nodeMetrics)
	}

	broker := newClientBroker(nodeMetrics)
	runner := newTunnelRunner(log, node.NodeID, broker, nodeMetrics)

	listeners, transportAddrs, caps, err := startTransportListeners(ctx, log, node, broker, nodeMetrics)
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()

	agent := &nodeagent.Agent{
		CenterURL:      node.Center,
		NodeID:         node.NodeID,
		NodeAddr:       node.NodeAddr,
		PublicDomain:   node.PublicDomain,
		RegionID:       node.Region,
		TenantID:       node.TenantID,
		Token:          node.Token,
		PortStart:      node.PortStart,
		PortEnd:        node.PortEnd,
		Transport:      node.Transport,
		TransportAddrs: transportAddrs,
		Capabilities:   caps,
		ActiveConns:    runner.TotalActiveConnections,
		Interval:       10 * time.Second,
	}
	go func() {
		backoff := time.Second
		for {
			err := agent.Run(ctx)
			if err == nil || ctx.Err() != nil {
				return
			}
			log.Printf("register failed: %v; retry in %s", err, backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 15*time.Second {
				backoff *= 2
			}
		}
	}()

	runner.Run(ctx, node.Center, node.NodeID, node.Token)
}

func startTransportListeners(ctx context.Context, log interface{ Printf(string, ...any) }, node config.Node, broker *clientBroker, m *metrics.NodeMetrics) ([]transport.Listener, map[string]string, []string, error) {
	primary := strings.ToLower(strings.TrimSpace(node.Transport))
	if primary == "" {
		primary = "tcp"
	}
	needsTLS := primary == "https" || primary == "quic" || node.HTTPSListen != "" || node.QUICListen != ""
	var serverTLS *tls.Config
	if needsTLS {
		var err error
		serverTLS, err = transport.LoadOrGenerateServerTLS(node.TLSCert, node.TLSKey, nil)
		if err != nil {
			return nil, nil, nil, err
		}
	}

	type listenerSpec struct {
		name      string
		listen    string
		advertise string
	}
	specs := []listenerSpec{{name: primary, listen: node.TunnelListen, advertise: node.NodeAddr}}
	if node.HTTPSListen != "" && primary != "https" {
		adv := node.HTTPSAddr
		if adv == "" {
			adv = deriveAdvertiseAddr(node.NodeAddr, node.HTTPSListen)
		}
		specs = append(specs, listenerSpec{name: "https", listen: node.HTTPSListen, advertise: adv})
	}
	if node.QUICListen != "" && primary != "quic" {
		adv := node.QUICAddr
		if adv == "" {
			adv = deriveAdvertiseAddr(node.NodeAddr, node.QUICListen)
		}
		specs = append(specs, listenerSpec{name: "quic", listen: node.QUICListen, advertise: adv})
	}

	listeners := make([]transport.Listener, 0, len(specs))
	addrs := make(map[string]string, len(specs))
	caps := []string{"tcp", "udp"}
	for _, spec := range specs {
		plugin, err := transport.Get(spec.name)
		if err != nil {
			return nil, nil, nil, err
		}
		ln, err := plugin.Listen(ctx, spec.listen, serverTLS)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("listen %s on %s: %w", spec.name, spec.listen, err)
		}
		listeners = append(listeners, ln)
		addrs[spec.name] = spec.advertise
		if spec.name != "tcp" {
			caps = append(caps, spec.name)
		}
		log.Printf("client tunnel (%s) listening on %s (advertised %s)", spec.name, spec.listen, spec.advertise)
		go serveClientTransport(ctx, log, node.NodeID, spec.name, ln, broker, m)
	}
	return listeners, addrs, caps, nil
}

func deriveAdvertiseAddr(nodeAddr, listenAddr string) string {
	host, _, err := net.SplitHostPort(nodeAddr)
	if err != nil || host == "" {
		host = "127.0.0.1"
	}
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		return listenAddr
	}
	return net.JoinHostPort(host, port)
}

func serveNodeMetrics(ctx context.Context, log interface{ Printf(string, ...any) }, listenAddr string, m *metrics.NodeMetrics) {
	mux := http.NewServeMux()
	mux.Handle("/metrics", m.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	srv := &http.Server{Addr: listenAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Printf("node metrics listening on %s", listenAddr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("node metrics stopped: %v", err)
	}
}
