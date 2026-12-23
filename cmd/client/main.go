package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/i18n"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/transport"
	_ "github.com/3130585774/netflow/pkg/transport/https"
	_ "github.com/3130585774/netflow/pkg/transport/quic"
	_ "github.com/3130585774/netflow/pkg/transport/tcp"
	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	configPath := flag.String("config", "", "optional client YAML config for multi-tunnel --mode run")
	centerFlag := flag.String("center", "", "center api (default http://127.0.0.1:18000)")
	mode := flag.String("mode", "tui", "tui|run|register|redeem|discover|create|status|close")
	usernameFlag := flag.String("username", "", "account username (or NETFLOW_USERNAME)")
	passwordFlag := flag.String("password", "", "account password (or NETFLOW_PASSWORD)")
	tokenFlag := flag.String("token", "", "api token (or NETFLOW_TOKEN)")
	card := flag.String("card", "", "redeem card code")
	tunnelIDFlag := flag.String("tunnel-id", "", "tunnel id (for --mode close)")
	clientIDFlag := flag.String("client-id", "", "client id")
	nodeID := flag.String("node-id", "", "target node (optional in create; auto-select if empty)")
	protocol := flag.String("protocol", "tcp", "forwarded service protocol: tcp|udp")
	transportFlag := flag.String("transport", "", "client-node tunnel transport: auto|tcp|https|quic")
	tlsCAFlag := flag.String("tls-ca", "", "optional CA PEM file for https/quic transport")
	tlsInsecureFlag := flag.Bool("tls-insecure", false, "skip TLS certificate verification for self-signed dev nodes")
	target := flag.String("target", "127.0.0.1:8080", "private service")
	extPort := flag.Int("external-port", 0, "external port on node (0 = auto allocate)")
	poolFlag := flag.Int("pool", 0, "min standby tunnel connections per tunnel (default 4)")
	maxPoolFlag := flag.Int("max-pool", 0, "max concurrent connections per tunnel (default 32)")
	lang := flag.String("lang", "auto", "language: auto|zh|en")
	flag.Parse()
	tr := i18n.New(*lang)

	cfg, err := loadClientConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *centerFlag != "" {
		cfg.Center = *centerFlag
	}
	if *usernameFlag != "" {
		cfg.Username = *usernameFlag
	}
	if *passwordFlag != "" {
		cfg.Password = *passwordFlag
	}
	if *tokenFlag != "" {
		cfg.Token = *tokenFlag
	}
	if *clientIDFlag != "" {
		cfg.ClientID = *clientIDFlag
	}
	if *transportFlag != "" {
		cfg.Transport = *transportFlag
	}
	if *tlsCAFlag != "" {
		cfg.TLSCA = *tlsCAFlag
	}
	if *tlsInsecureFlag {
		cfg.TLSInsecure = true
	}
	if *poolFlag > 0 {
		cfg.Pool = *poolFlag
	}
	if *maxPoolFlag > 0 {
		cfg.MaxPool = *maxPoolFlag
	}
	sessionPath := defaultSessionPath()

	tlsCfg, err := transport.ClientTLS(cfg.TLSCA, "", cfg.TLSInsecure, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	opts := dialOptions{
		PreferredTransport: strings.ToLower(strings.TrimSpace(cfg.Transport)),
		TLSConfig:          tlsCfg,
		MaxPool:            cfg.MaxPool,
	}

	if *mode == "register" {
		u, err := registerUser(cfg.Center, cfg.Username, cfg.Password)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%s: %s\n", tr.Text("registered", "注册成功"), u.Username)
		return
	}

	if *mode == "tui" {
		if _, err := tea.NewProgram(newTUIModel(cfg.Center, sessionPath, tr, opts)).Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	apiToken := resolveAPIToken(cfg, sessionPath)

	switch *mode {
	case "redeem":
		if apiToken == "" {
			fmt.Fprintln(os.Stderr, tr.Text("login is required to redeem card", "兑换卡密需要先登录"))
			os.Exit(1)
		}
		entitlement, err := redeemCard(cfg.Center, apiToken, *card)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%s: plan=%s expires=%s regions=%s\n", tr.Text("card redeemed", "卡密兑换成功"), entitlement.PlanID, entitlement.ExpiresAt.Format(time.RFC3339), strings.Join(entitlement.Regions, ","))
		return
	case "status":
		runStatusMode(cfg.Center, apiToken, tr)
		return
	case "close":
		if strings.TrimSpace(*tunnelIDFlag) == "" {
			fmt.Fprintln(os.Stderr, tr.Text("--tunnel-id is required", "请传入 --tunnel-id"))
			os.Exit(1)
		}
		if err := closeTunnelRemote(cfg.Center, apiToken, strings.TrimSpace(*tunnelIDFlag)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%s: %s\n", tr.Text("tunnel closed", "隧道已关闭"), *tunnelIDFlag)
		return
	case "run":
		runDeclarativeMode(cfg, apiToken, opts, tr)
		return
	}

	nodes, err := fetchNodes(cfg.Center, apiToken)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	probed := probeNodes(nodes, opts)
	printNodes(probed, tr)
	if *mode == "discover" {
		return
	}

	var chosen *probedNode
	if *nodeID == "" {
		chosen = selectBestNode(probed)
		if chosen == nil {
			fmt.Fprintln(os.Stderr, tr.Text("no reachable node", "没有可用节点"))
			os.Exit(1)
		}
		*nodeID = chosen.Node.NodeID
		fmt.Printf("%s: %s (%s) %s=%s\n", tr.Text("auto-selected node", "已自动选择节点"), chosen.Node.NodeID, chosen.TransportName, tr.Text("latency", "延迟"), chosen.Latency)
	} else {
		for i := range probed {
			if probed[i].Node.NodeID == *nodeID {
				chosen = &probed[i]
				break
			}
		}
	}

	out, err := createTunnel(cfg.Center, apiToken, proto.CreateTunnelRequest{
		ClientID:     cfg.ClientID,
		NodeID:       *nodeID,
		Protocol:     *protocol,
		TargetAddr:   *target,
		ExternalPort: *extPort,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	trName, dialAddr := resolveNodeTransport(nodeByID(nodes, out.NodeID), opts.PreferredTransport)
	if chosen != nil && chosen.DialAddr != "" {
		trName, dialAddr = chosen.TransportName, chosen.DialAddr
	}
	if dialAddr == "" {
		fmt.Fprintf(os.Stderr, "%s: %s\n", tr.Text("node not found", "节点不存在"), out.NodeID)
		os.Exit(1)
	}
	fmt.Printf("%s: %s=%s %s=%s %s=%s %s=%s tunnel_id=%s\n",
		tr.Text("tunnel created", "隧道已创建"),
		tr.Text("node", "节点"), out.NodeID,
		tr.Text("transport", "传输"), trName,
		tr.Text("public", "公网地址"), publicAddr(out.PublicHost, out.ExternalPort),
		tr.Text("target", "目标"), out.TargetAddr,
		out.TunnelID,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	relayRunner := &TunnelRelay{
		Tunnel:        out,
		TransportName: trName,
		NodeAddr:      dialAddr,
		TLSConfig:     opts.TLSConfig,
		Target:        *target,
		MinPool:       cfg.Pool,
		MaxPool:       cfg.MaxPool,
		Verbose:       true,
	}
	relayRunner.Run(ctx)
	_ = closeTunnelRemote(cfg.Center, apiToken, out.TunnelID)
}

func resolveAPIToken(cfg ClientConfig, sessionPath string) string {
	if cfg.Token != "" {
		return cfg.Token
	}
	if cfg.Username != "" {
		out, err := login(cfg.Center, cfg.Username, cfg.Password)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = saveSession(sessionPath, cfg.Center, out.Token, out.User)
		return out.Token
	}
	if saved, err := loadSavedSession(sessionPath, cfg.Center); err == nil {
		return saved.Token
	}
	return ""
}

func runStatusMode(center, token string, tr i18n.T) {
	if token == "" {
		fmt.Fprintln(os.Stderr, tr.Text("login required (pass --username/--password, --token, or login via TUI first)", "请先登录（传入 --username/--password、--token 或通过 TUI 登录）"))
		os.Exit(1)
	}
	me, err := fetchMe(center, token)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tunnels, err := fetchTunnels(center, token)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%s: %s (tenant=%s plan=%s limit=%d regions=%s)\n",
		tr.Text("account", "账号"), me.Username, me.TenantID, me.PlanID, me.TunnelLimit, strings.Join(me.Regions, ","))
	fmt.Printf("%s (%d):\n", tr.Text("tunnels", "隧道列表"), len(tunnels))
	for _, t := range tunnels {
		fmt.Printf("- %s [%s] %s -> %s status=%s rx=%s tx=%s\n",
			t.TunnelID, strings.ToUpper(t.Protocol), publicAddr(t.PublicHost, t.ExternalPort), t.TargetAddr, t.Status, formatBytes(t.RxBytes), formatBytes(t.TxBytes))
	}
}

func runDeclarativeMode(cfg ClientConfig, token string, opts dialOptions, tr i18n.T) {
	if len(cfg.Tunnels) == 0 {
		fmt.Fprintln(os.Stderr, tr.Text("no tunnels configured in --config file", "配置文件中未定义任何 tunnels"))
		os.Exit(1)
	}
	nodes, err := fetchNodes(cfg.Center, token)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	probed := probeNodes(nodes, opts)
	best := selectBestNode(probed)
	if best == nil {
		fmt.Fprintln(os.Stderr, tr.Text("no reachable node", "没有可用节点"))
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var created []proto.TunnelInfo
	var wg sync.WaitGroup
	for _, spec := range cfg.Tunnels {
		targetNode := spec.NodeID
		if targetNode == "" {
			targetNode = best.Node.NodeID
		}
		protoName := spec.Protocol
		if protoName == "" {
			protoName = "tcp"
		}
		t, err := createTunnel(cfg.Center, token, proto.CreateTunnelRequest{
			ClientID:     cfg.ClientID,
			NodeID:       targetNode,
			Protocol:     protoName,
			TargetAddr:   spec.Target,
			ExternalPort: spec.ExternalPort,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "tunnel %s (%s) failed: %v\n", spec.Name, spec.Target, err)
			continue
		}
		prefTr := spec.Transport
		if prefTr == "" {
			prefTr = opts.PreferredTransport
		}
		trName, dialAddr := resolveNodeTransport(nodeByID(nodes, t.NodeID), prefTr)
		fmt.Printf("running [%s] %s (%s/%s) %s -> %s\n",
			spec.Name, t.TunnelID, strings.ToUpper(t.Protocol), trName, publicAddr(t.PublicHost, t.ExternalPort), t.TargetAddr)
		created = append(created, t)
		runner := &TunnelRelay{
			Tunnel:        t,
			TransportName: trName,
			NodeAddr:      dialAddr,
			TLSConfig:     opts.TLSConfig,
			Target:        t.TargetAddr,
			MinPool:       cfg.Pool,
			MaxPool:       cfg.MaxPool,
			Verbose:       true,
		}
		wg.Add(1)
		go func(r *TunnelRelay) {
			defer wg.Done()
			r.Run(ctx)
		}(runner)
	}
	if len(created) == 0 {
		os.Exit(1)
	}
	<-ctx.Done()
	wg.Wait()
	for _, t := range created {
		_ = closeTunnelRemote(cfg.Center, token, t.TunnelID)
	}
}
