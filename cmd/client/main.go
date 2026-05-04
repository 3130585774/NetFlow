package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/3130585774/netflow/pkg/i18n"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type probedNode struct {
	Node    proto.NodeInfo
	Latency time.Duration
	Err     error
}

func main() {
	center := flag.String("center", "http://127.0.0.1:18000", "center api")
	mode := flag.String("mode", "tui", "tui|register|redeem|discover|create")
	username := flag.String("username", "", "account username")
	password := flag.String("password", "", "account password")
	token := flag.String("token", "", "api token")
	card := flag.String("card", "", "redeem card code")
	clientID := flag.String("client-id", "client-1", "client id")
	nodeID := flag.String("node-id", "", "target node (optional in create; auto-select if empty)")
	protocol := flag.String("protocol", "tcp", "transport protocol")
	target := flag.String("target", "127.0.0.1:8080", "private service")
	extPort := flag.Int("external-port", 0, "external port on node (0 = auto allocate)")
	pool := flag.Int("pool", 4, "number of standby tunnel connections to node")
	lang := flag.String("lang", "auto", "language: auto|zh|en")
	flag.Parse()
	tr := i18n.New(*lang)

	if *mode == "register" {
		u, err := registerUser(*center, *username, *password)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%s: %s\n", tr.Text("registered", "注册成功"), u.Username)
		return
	}

	if *mode == "tui" {
		if _, err := tea.NewProgram(newTUIModel(*center, tr)).Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	apiToken := *token
	if apiToken == "" && *username != "" {
		login, err := login(*center, *username, *password)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		apiToken = login.Token
	}

	if *mode == "redeem" {
		if apiToken == "" {
			fmt.Fprintln(os.Stderr, tr.Text("login is required to redeem card", "兑换卡密需要先登录"))
			os.Exit(1)
		}
		entitlement, err := redeemCard(*center, apiToken, *card)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%s: plan=%s expires=%s regions=%s\n", tr.Text("card redeemed", "卡密兑换成功"), entitlement.PlanID, entitlement.ExpiresAt.Format(time.RFC3339), strings.Join(entitlement.Regions, ","))
		return
	}

	nodes, err := fetchNodes(*center, apiToken)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	probed := probeNodes(nodes)
	printNodes(probed, tr)
	if *mode == "discover" {
		return
	}

	if *nodeID == "" {
		best := selectBestNode(probed)
		if best == nil {
			fmt.Fprintln(os.Stderr, tr.Text("no reachable node", "没有可用节点"))
			os.Exit(1)
		}
		*nodeID = best.Node.NodeID
		fmt.Printf("%s: %s %s=%s\n", tr.Text("auto-selected node", "已自动选择节点"), best.Node.NodeID, tr.Text("latency", "延迟"), best.Latency)
	}

	out, err := createTunnel(*center, apiToken, proto.CreateTunnelRequest{ClientID: *clientID, NodeID: *nodeID, Protocol: *protocol, TargetAddr: *target, ExternalPort: *extPort})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	nodeAddr := nodeAddrByID(nodes, out.NodeID)
	if nodeAddr == "" {
		fmt.Fprintf(os.Stderr, "%s: %s\n", tr.Text("node not found", "节点不存在"), out.NodeID)
		os.Exit(1)
	}
	fmt.Printf("%s: %s=%s %s=%s %s=%s tunnel_id=%s\n", tr.Text("tunnel created", "隧道已创建"), tr.Text("node", "节点"), out.NodeID, tr.Text("public", "公网地址"), publicAddr(nodeAddr, out.ExternalPort), tr.Text("target", "目标"), out.TargetAddr, out.TunnelID)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runTunnelClient(ctx, out.TunnelID, out.TunnelSecret, nodeAddr, *target, *pool, true)
}

func login(center, username, password string) (proto.LoginResponse, error) {
	body, _ := json.Marshal(proto.LoginRequest{Username: username, Password: password})
	resp, err := http.Post(center+"/api/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return proto.LoginResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return proto.LoginResponse{}, fmt.Errorf("login failed: status=%d", resp.StatusCode)
	}
	var out proto.LoginResponse
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func registerUser(center, username, password string) (proto.UserInfo, error) {
	body, _ := json.Marshal(proto.RegisterUserRequest{Username: username, Password: password})
	resp, err := http.Post(center+"/api/auth/register", "application/json", bytes.NewReader(body))
	if err != nil {
		return proto.UserInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var api proto.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&api)
		return proto.UserInfo{}, fmt.Errorf("register failed: status=%d error=%s", resp.StatusCode, api.Error)
	}
	var out proto.UserInfo
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func redeemCard(center, token, code string) (proto.EntitlementInfo, error) {
	body, _ := json.Marshal(proto.RedeemCardRequest{Code: code})
	req, _ := http.NewRequest(http.MethodPost, center+"/api/cards/redeem", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var api proto.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&api)
		return proto.EntitlementInfo{}, fmt.Errorf("redeem failed: status=%d error=%s", resp.StatusCode, api.Error)
	}
	var out proto.EntitlementInfo
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func createTunnel(center, token string, req proto.CreateTunnelRequest) (proto.TunnelInfo, error) {
	if err := req.Validate(); err != nil {
		return proto.TunnelInfo{}, err
	}
	body, _ := json.Marshal(req)
	httpReq, _ := http.NewRequest(http.MethodPost, center+"/api/tunnels", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	if token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return proto.TunnelInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var api proto.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&api)
		return proto.TunnelInfo{}, fmt.Errorf("create tunnel failed: status=%d error=%s", resp.StatusCode, api.Error)
	}
	var out proto.TunnelInfo
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func runTunnelClient(ctx context.Context, tunnelID, secret, nodeAddr, target string, pool int, verbose bool) {
	if pool <= 0 {
		pool = 1
	}
	for i := 0; i < pool; i++ {
		go tunnelWorker(ctx, i+1, tunnelID, secret, nodeAddr, target, verbose)
	}
	<-ctx.Done()
}

func tunnelWorker(ctx context.Context, workerID int, tunnelID, secret, nodeAddr, target string, verbose bool) {
	for ctx.Err() == nil {
		if err := serveOneTunnelConn(ctx, tunnelID, secret, nodeAddr, target); err != nil && ctx.Err() == nil {
			if verbose && !errors.Is(err, io.EOF) {
				fmt.Fprintf(os.Stderr, "tunnel worker %d: %v\n", workerID, err)
			}
			time.Sleep(time.Second)
		}
	}
}

func serveOneTunnelConn(ctx context.Context, tunnelID, secret, nodeAddr, target string) error {
	conn, err := net.DialTimeout("tcp", nodeAddr, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "{\"tunnel_id\":%q,\"secret\":%q}\n", tunnelID, secret); err != nil {
		return err
	}

	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	switch strings.TrimSpace(line) {
	case "START":
		return serveTCPRelay(target, conn, reader)
	case "START_UDP":
		return serveUDPRelay(target, conn)
	default:
		return fmt.Errorf("unexpected node message: %q", strings.TrimSpace(line))
	}
}

func serveTCPRelay(target string, conn net.Conn, reader io.Reader) error {
	local, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return err
	}
	defer local.Close()
	pipe(local, conn, reader)
	return nil
}

func serveUDPRelay(target string, conn net.Conn) error {
	packet, err := readFrame(conn)
	if err != nil {
		return err
	}
	local, err := net.DialTimeout("udp", target, 5*time.Second)
	if err != nil {
		return err
	}
	defer local.Close()
	if _, err := local.Write(packet); err != nil {
		return err
	}
	_ = local.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64*1024)
	n, err := local.Read(buf)
	if err != nil {
		return writeFrame(conn, nil)
	}
	return writeFrame(conn, buf[:n])
}

func writeFrame(w io.Writer, data []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return nil, nil
	}
	buf := make([]byte, n)
	_, err := io.ReadFull(r, buf)
	return buf, err
}

func pipe(local net.Conn, node net.Conn, nodeReader io.Reader) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(local, nodeReader)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(node, local)
		done <- struct{}{}
	}()
	<-done
}

func fetchNodes(center, token string) ([]proto.NodeInfo, error) {
	req, _ := http.NewRequest(http.MethodGet, center+"/api/nodes/available", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var nodes []proto.NodeInfo
	return nodes, json.NewDecoder(resp.Body).Decode(&nodes)
}
func probeNodes(nodes []proto.NodeInfo) []probedNode {
	out := make([]probedNode, 0, len(nodes))
	for _, n := range nodes {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", n.Addr, 1200*time.Millisecond)
		lat := time.Since(start)
		if conn != nil {
			conn.Close()
		}
		out = append(out, probedNode{Node: n, Latency: lat, Err: err})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Latency < out[j].Latency })
	return out
}
func selectBestNode(in []probedNode) *probedNode {
	for i := range in {
		if in[i].Err == nil {
			return &in[i]
		}
	}
	return nil
}
func printNodes(in []probedNode, tr i18n.T) {
	fmt.Println(tr.Text("available nodes:", "可用节点:"))
	for _, n := range in {
		if n.Err != nil {
			fmt.Printf("- %s (%s): %s (%v)\n", n.Node.NodeID, n.Node.Addr, tr.Text("unreachable", "不可达"), n.Err)
			continue
		}
		fmt.Printf("- %s (%s): %s\n", n.Node.NodeID, n.Node.Addr, n.Latency)
	}
}
func nodeAddrByID(nodes []proto.NodeInfo, id string) string {
	for _, n := range nodes {
		if n.NodeID == id {
			return n.Addr
		}
	}
	return ""
}

func publicAddr(nodeAddr string, port int) string {
	host, _, err := net.SplitHostPort(nodeAddr)
	if err != nil {
		host = nodeAddr
	}
	return net.JoinHostPort(host, fmt.Sprintf("%d", port))
}

type tuiModel struct {
	center       string
	tr           i18n.T
	step         int
	inputs       []textinput.Model
	focus        int
	token        string
	user         proto.UserInfo
	nodes        []proto.NodeInfo
	probed       []probedNode
	selectedNode int
	tunnel       proto.TunnelInfo
	err          string
	status       string
}

func newTUIModel(center string, tr i18n.T) tuiModel {
	labels := []string{
		tr.Text("username", "用户名"),
		tr.Text("password", "密码"),
		tr.Text("local target", "本地目标"),
		tr.Text("protocol", "协议"),
		tr.Text("client id", "客户端 ID"),
	}
	inputs := make([]textinput.Model, len(labels))
	for i, label := range labels {
		ti := textinput.New()
		ti.Placeholder = label
		ti.CharLimit = 128
		if i == 0 {
			ti.Focus()
		}
		if i == 1 {
			ti.EchoMode = textinput.EchoPassword
		}
		if i == 2 {
			ti.SetValue("127.0.0.1:8080")
		}
		if i == 3 {
			ti.SetValue("tcp")
		}
		if i == 4 {
			ti.SetValue("client-tui")
		}
		inputs[i] = ti
	}
	return tuiModel{center: center, tr: tr, inputs: inputs, status: tr.Text("login to NetFlow center", "登录 NetFlow 中心端")}
}

func (m tuiModel) Init() tea.Cmd { return textinput.Blink }

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			return m, tea.Quit
		case "up", "k":
			if m.step == 1 {
				m.selectedNode = m.prevReachableNode(m.selectedNode)
				return m, nil
			}
		case "down", "j":
			if m.step == 1 {
				m.selectedNode = m.nextReachableNode(m.selectedNode)
				return m, nil
			}
		case "tab", "shift+tab":
			if m.step != 0 {
				return m, nil
			}
			m.inputs[m.focus].Blur()
			if msg.String() == "shift+tab" {
				m.focus--
				if m.focus < 0 {
					m.focus = len(m.inputs) - 1
				}
			} else {
				m.focus = (m.focus + 1) % len(m.inputs)
			}
			m.inputs[m.focus].Focus()
			return m, nil
		case "enter":
			if m.step == 0 {
				out, err := login(m.center, m.inputs[0].Value(), m.inputs[1].Value())
				if err != nil {
					m.err = err.Error()
					return m, nil
				}
				m.token, m.user, m.step, m.err = out.Token, out.User, 1, ""
				nodes, err := fetchNodes(m.center, m.token)
				if err != nil {
					m.err = err.Error()
					return m, nil
				}
				m.nodes = nodes
				m.probed = probeNodes(nodes)
				m.selectedNode = firstReachableNode(m.probed)
				m.status = m.tr.Text("fastest node selected by default; use up/down to choose another", "默认选择延迟最低节点；可用上下键切换")
				return m, nil
			}
			if m.step == 1 {
				if m.selectedNode < 0 || m.selectedNode >= len(m.probed) || m.probed[m.selectedNode].Err != nil {
					m.err = m.tr.Text("no reachable node", "没有可用节点")
					return m, nil
				}
				selected := m.probed[m.selectedNode]
				t, err := createTunnel(m.center, m.token, proto.CreateTunnelRequest{ClientID: m.inputs[4].Value(), NodeID: selected.Node.NodeID, Protocol: strings.ToLower(m.inputs[3].Value()), TargetAddr: m.inputs[2].Value()})
				if err != nil {
					m.err = err.Error()
					return m, nil
				}
				m.tunnel, m.step, m.err = t, 2, ""
				m.status = m.tr.Text("relay running; keep this window open", "转发运行中；请保持此窗口打开")
				go runTunnelClient(context.Background(), t.TunnelID, t.TunnelSecret, selected.Node.Addr, t.TargetAddr, 4, false)
				return m, nil
			}
		}
	}
	var cmds []tea.Cmd
	if m.step == 0 {
		for i := range m.inputs {
			var cmd tea.Cmd
			m.inputs[i], cmd = m.inputs[i].Update(msg)
			cmds = append(cmds, cmd)
		}
	}
	return m, tea.Batch(cmds...)
}

func (m tuiModel) View() string {
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("63")).Render(m.tr.Text("NetFlow Client", "NetFlow 客户端"))
	var b strings.Builder
	b.WriteString(title + "\n\n")
	if m.err != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Render(m.err) + "\n\n")
	}
	b.WriteString(m.status + "\n\n")
	switch m.step {
	case 0:
		for _, in := range m.inputs {
			b.WriteString(in.View() + "\n")
		}
		b.WriteString("\n" + m.tr.Text("enter login, tab switch, esc quit", "回车登录，Tab 切换，Esc 退出") + "\n")
	case 1:
		b.WriteString(m.tr.Text("available nodes:", "可用节点:") + "\n")
		for i, n := range m.probed {
			cursor := "  "
			if i == m.selectedNode {
				cursor = "> "
			}
			if n.Err != nil {
				b.WriteString(fmt.Sprintf("%s%s %s %s\n", cursor, n.Node.NodeID, n.Node.Addr, m.tr.Text("unreachable", "不可达")))
			} else {
				b.WriteString(fmt.Sprintf("%s%s %s %s=%s\n", cursor, n.Node.NodeID, n.Node.Addr, m.tr.Text("latency", "延迟"), n.Latency))
			}
		}
		b.WriteString("\n" + m.tr.Text("up/down choose node, enter create tunnel", "上下键选择节点，回车创建隧道") + "\n")
	case 2:
		b.WriteString(fmt.Sprintf("%s: %s:%d\n", m.tr.Text("public", "公网地址"), m.tunnel.PublicHost, m.tunnel.ExternalPort))
		b.WriteString(fmt.Sprintf("%s: %s\n", m.tr.Text("target", "目标"), m.tunnel.TargetAddr))
		b.WriteString(fmt.Sprintf("%s: %s\n", m.tr.Text("protocol", "协议"), m.tunnel.Protocol))
		b.WriteString(fmt.Sprintf("%s: %d B/s\n", m.tr.Text("rate limit", "限速"), m.tunnel.RateLimitBPS))
		b.WriteString("\n" + m.tr.Text("esc quit", "Esc 退出") + "\n")
	}
	return b.String()
}

func firstReachableNode(nodes []probedNode) int {
	for i := range nodes {
		if nodes[i].Err == nil {
			return i
		}
	}
	return -1
}

func (m tuiModel) nextReachableNode(current int) int {
	if len(m.probed) == 0 {
		return -1
	}
	for step := 1; step <= len(m.probed); step++ {
		idx := (current + step + len(m.probed)) % len(m.probed)
		if m.probed[idx].Err == nil {
			return idx
		}
	}
	return current
}

func (m tuiModel) prevReachableNode(current int) int {
	if len(m.probed) == 0 {
		return -1
	}
	for step := 1; step <= len(m.probed); step++ {
		idx := (current - step + len(m.probed)) % len(m.probed)
		if m.probed[idx].Err == nil {
			return idx
		}
	}
	return current
}
