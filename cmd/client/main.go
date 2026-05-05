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
	if resp.StatusCode >= 300 {
		var api proto.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&api)
		return nil, fmt.Errorf("fetch nodes failed: status=%d error=%s", resp.StatusCode, api.Error)
	}
	var nodes []proto.NodeInfo
	return nodes, json.NewDecoder(resp.Body).Decode(&nodes)
}

func fetchTunnels(center, token string) ([]proto.TunnelInfo, error) {
	req, _ := http.NewRequest(http.MethodGet, center+"/api/tunnels", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var api proto.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&api)
		return nil, fmt.Errorf("fetch tunnels failed: status=%d error=%s", resp.StatusCode, api.Error)
	}
	var tunnels []proto.TunnelInfo
	return tunnels, json.NewDecoder(resp.Body).Decode(&tunnels)
}
func probeNodes(nodes []proto.NodeInfo) []probedNode {
	out := make([]probedNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Status != "" && n.Status != "online" {
			out = append(out, probedNode{Node: n, Err: fmt.Errorf("%s", n.Status)})
			continue
		}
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
	width        int
	loginInputs  []textinput.Model
	createInputs []textinput.Model
	redeemInput  textinput.Model
	focus        int
	menuIndex    int
	protocol     int
	token        string
	user         proto.UserInfo
	nodes        []proto.NodeInfo
	probed       []probedNode
	selectedNode int
	tunnels      []proto.TunnelInfo
	active       []activeTunnel
	err          string
	status       string
}

type activeTunnel struct {
	Tunnel proto.TunnelInfo
	Cancel context.CancelFunc
}

const (
	tuiStepLogin = iota
	tuiStepDashboard
	tuiStepCreate
	tuiStepRedeem
)

var (
	tuiAccent     = lipgloss.Color("43")
	tuiMuted      = lipgloss.Color("245")
	tuiDanger     = lipgloss.Color("196")
	tuiPanelStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("238")).Padding(1, 2)
	tuiTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(tuiAccent)
	tuiSubtle     = lipgloss.NewStyle().Foreground(tuiMuted)
	tuiErrorStyle = lipgloss.NewStyle().Foreground(tuiDanger).Border(lipgloss.RoundedBorder()).BorderForeground(tuiDanger).Padding(0, 1)
	tuiHelpStyle  = lipgloss.NewStyle().Foreground(tuiMuted)
	tuiChipStyle  = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("239")).Padding(0, 1)
	tuiActiveChip = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(tuiAccent).Padding(0, 1).Bold(true)
	tuiMenuStyle  = lipgloss.NewStyle().Padding(0, 1)
	tuiMenuActive = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(tuiAccent).Padding(0, 1).Bold(true)
	tuiSegment    = lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Background(lipgloss.Color("236")).Padding(0, 2)
	tuiSegmentOn  = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(tuiAccent).Padding(0, 2).Bold(true)
)

func newTUIModel(center string, tr i18n.T) tuiModel {
	loginLabels := []string{
		tr.Text("username", "用户名"),
		tr.Text("password", "密码"),
	}
	loginInputs := make([]textinput.Model, len(loginLabels))
	for i, label := range loginLabels {
		ti := textinput.New()
		ti.Placeholder = label
		ti.CharLimit = 128
		ti.PromptStyle = lipgloss.NewStyle().Foreground(tuiAccent)
		ti.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
		if i == 0 {
			ti.Focus()
		}
		if i == 1 {
			ti.EchoMode = textinput.EchoPassword
		}
		loginInputs[i] = ti
	}
	createLabels := []string{
		tr.Text("local target", "本地目标"),
		tr.Text("client id", "客户端 ID"),
		tr.Text("external port", "公网端口"),
	}
	createInputs := make([]textinput.Model, len(createLabels))
	for i, label := range createLabels {
		ti := textinput.New()
		ti.Placeholder = label
		ti.CharLimit = 128
		ti.PromptStyle = lipgloss.NewStyle().Foreground(tuiAccent)
		ti.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
		if i == 0 {
			ti.SetValue("127.0.0.1:8080")
		}
		if i == 1 {
			ti.SetValue("client-tui")
		}
		if i == 2 {
			ti.SetValue("0")
		}
		createInputs[i] = ti
	}
	redeemInput := textinput.New()
	redeemInput.Placeholder = tr.Text("redeem card code", "卡密")
	redeemInput.CharLimit = 128
	redeemInput.PromptStyle = lipgloss.NewStyle().Foreground(tuiAccent)
	redeemInput.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	return tuiModel{center: center, tr: tr, loginInputs: loginInputs, createInputs: createInputs, redeemInput: redeemInput, selectedNode: -1, status: tr.Text("login to NetFlow center", "登录 NetFlow 中心端")}
}

func (m tuiModel) Init() tea.Cmd { return textinput.Blink }

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			if m.step != tuiStepDashboard && m.step != tuiStepLogin {
				m.step = tuiStepDashboard
				m.focus = 0
				m.err = ""
				m.status = m.tr.Text("back to dashboard", "已返回主菜单")
				return m, nil
			}
			m.stopAll()
			return m, tea.Quit
		case "up", "k":
			if m.step == tuiStepDashboard {
				m.menuIndex = (m.menuIndex - 1 + len(m.menuItems())) % len(m.menuItems())
				return m, nil
			}
			if m.step == tuiStepCreate && m.focus == 4 {
				m.selectedNode = m.prevReachableNode(m.selectedNode)
				return m, nil
			}
		case "down", "j":
			if m.step == tuiStepDashboard {
				m.menuIndex = (m.menuIndex + 1) % len(m.menuItems())
				return m, nil
			}
			if m.step == tuiStepCreate && m.focus == 4 {
				m.selectedNode = m.nextReachableNode(m.selectedNode)
				return m, nil
			}
		case "left", "right", " ":
			if m.step == tuiStepCreate && m.focus == 3 {
				m.protocol = 1 - m.protocol
				return m, nil
			}
		case "tab", "shift+tab":
			if m.step == tuiStepLogin {
				m.loginInputs[m.focus].Blur()
				if msg.String() == "shift+tab" {
					m.focus--
					if m.focus < 0 {
						m.focus = len(m.loginInputs) - 1
					}
				} else {
					m.focus = (m.focus + 1) % len(m.loginInputs)
				}
				m.loginInputs[m.focus].Focus()
				return m, nil
			}
			if m.step != tuiStepCreate {
				return m, nil
			}
			if m.focus < len(m.createInputs) {
				m.createInputs[m.focus].Blur()
			}
			if msg.String() == "shift+tab" {
				m.focus--
				if m.focus < 0 {
					m.focus = 4
				}
			} else {
				m.focus = (m.focus + 1) % 5
			}
			if m.focus < len(m.createInputs) {
				m.createInputs[m.focus].Focus()
			}
			return m, nil
		case "enter":
			var cmd tea.Cmd
			m, cmd = m.handleEnter()
			return m, cmd
		case "r":
			if m.step == tuiStepDashboard {
				m.refreshAfterLogin()
				return m, nil
			}
		case "c":
			if m.step == tuiStepDashboard {
				m.prepareCreate()
				return m, nil
			}
		case "x":
			if m.step == tuiStepDashboard {
				m.stopAll()
				m.active = nil
				m.status = m.tr.Text("all local relays stopped", "已停止所有本地转发")
				return m, nil
			}
		}
	}
	var cmds []tea.Cmd
	if m.step == tuiStepLogin {
		for i := range m.loginInputs {
			var cmd tea.Cmd
			m.loginInputs[i], cmd = m.loginInputs[i].Update(msg)
			cmds = append(cmds, cmd)
		}
	}
	if m.step == tuiStepCreate {
		for i := range m.createInputs {
			var cmd tea.Cmd
			m.createInputs[i], cmd = m.createInputs[i].Update(msg)
			cmds = append(cmds, cmd)
		}
	}
	if m.step == tuiStepRedeem {
		var cmd tea.Cmd
		m.redeemInput, cmd = m.redeemInput.Update(msg)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

func (m tuiModel) handleEnter() (tuiModel, tea.Cmd) {
	switch m.step {
	case tuiStepLogin:
		out, err := login(m.center, m.loginInputs[0].Value(), m.loginInputs[1].Value())
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		m.token, m.user, m.step, m.err = out.Token, out.User, tuiStepDashboard, ""
		m.refreshAfterLogin()
		m.status = m.tr.Text("choose an action", "选择一个操作")
		return m, nil
	case tuiStepDashboard:
		switch m.menuIndex {
		case 0:
			m.prepareCreate()
		case 1:
			m.step = tuiStepRedeem
			m.redeemInput.Focus()
			m.status = m.tr.Text("enter card code", "输入卡密")
		case 2:
			m.refreshAfterLogin()
		case 3:
			m.stopAll()
			return m, tea.Quit
		}
	case tuiStepCreate:
		if m.selectedNode < 0 || m.selectedNode >= len(m.probed) || m.probed[m.selectedNode].Err != nil {
			m.err = m.tr.Text("no reachable node", "没有可用节点")
			return m, nil
		}
		selected := m.probed[m.selectedNode]
		extPort := 0
		if raw := strings.TrimSpace(m.createInputs[2].Value()); raw != "" && raw != "0" {
			if _, err := fmt.Sscanf(raw, "%d", &extPort); err != nil {
				m.err = m.tr.Text("external port must be a number", "公网端口必须是数字")
				return m, nil
			}
		}
		t, err := createTunnel(m.center, m.token, proto.CreateTunnelRequest{ClientID: m.createInputs[1].Value(), NodeID: selected.Node.NodeID, Protocol: m.protocolValue(), TargetAddr: m.createInputs[0].Value(), ExternalPort: extPort})
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		go runTunnelClient(ctx, t.TunnelID, t.TunnelSecret, selected.Node.Addr, t.TargetAddr, 4, false)
		m.active = append(m.active, activeTunnel{Tunnel: t, Cancel: cancel})
		m.tunnels = append([]proto.TunnelInfo{t}, m.tunnels...)
		m.step, m.focus, m.err = tuiStepDashboard, 0, ""
		m.status = fmt.Sprintf("%s: %s", m.tr.Text("tunnel running", "隧道运行中"), publicAddr(t.PublicHost, t.ExternalPort))
	case tuiStepRedeem:
		ent, err := redeemCard(m.center, m.token, m.redeemInput.Value())
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		m.redeemInput.SetValue("")
		m.redeemInput.Blur()
		m.step, m.err = tuiStepDashboard, ""
		m.status = fmt.Sprintf("%s: %s", m.tr.Text("card redeemed", "卡密兑换成功"), ent.PlanID)
		m.refreshAfterLogin()
	}
	return m, nil
}

func (m *tuiModel) refreshAfterLogin() {
	nodes, err := fetchNodes(m.center, m.token)
	if err != nil {
		m.err = err.Error()
		return
	}
	tunnels, err := fetchTunnels(m.center, m.token)
	if err != nil {
		m.err = err.Error()
		return
	}
	m.nodes = nodes
	m.tunnels = tunnels
	m.probed = probeNodes(nodes)
	m.selectedNode = firstReachableNode(m.probed)
	m.err = ""
	m.status = m.tr.Text("data refreshed", "数据已刷新")
}

func (m *tuiModel) prepareCreate() {
	for i := range m.createInputs {
		m.createInputs[i].Blur()
	}
	m.focus = 0
	m.createInputs[0].Focus()
	m.selectedNode = firstReachableNode(m.probed)
	m.step = tuiStepCreate
	m.err = ""
	m.status = m.tr.Text("fill target, choose protocol and node, enter to create", "填写目标，选择协议和节点，回车创建")
}

func (m tuiModel) protocolValue() string {
	if m.protocol == 1 {
		return "udp"
	}
	return "tcp"
}

func (m tuiModel) menuItems() []string {
	return []string{
		m.tr.Text("create tunnel", "创建隧道"),
		m.tr.Text("redeem card", "兑换卡密"),
		m.tr.Text("refresh", "刷新数据"),
		m.tr.Text("quit", "退出"),
	}
}

func (m tuiModel) stopAll() {
	for _, active := range m.active {
		if active.Cancel != nil {
			active.Cancel()
		}
	}
}

func (m tuiModel) View() string {
	title := tuiTitleStyle.Render("◆ " + m.tr.Text("NetFlow Client", "NetFlow 客户端"))
	var b strings.Builder
	b.WriteString(title + "  " + tuiSubtle.Render(m.center) + "\n")
	if m.err != "" {
		b.WriteString("\n" + tuiErrorStyle.Render(m.err) + "\n")
	}
	b.WriteString("\n" + m.statusLine() + "\n\n")
	switch m.step {
	case tuiStepLogin:
		var body strings.Builder
		for _, in := range m.loginInputs {
			body.WriteString(in.View() + "\n")
		}
		body.WriteString("\n" + tuiHelpStyle.Render(m.tr.Text("enter login, tab switch, esc quit", "回车登录，Tab 切换，Esc 退出")) + "\n")
		b.WriteString(m.panel(m.tr.Text("Login", "登录"), body.String()))
	case tuiStepDashboard:
		var left strings.Builder
		left.WriteString(tuiSubtle.Render(m.tr.Text("account", "账号")) + "\n")
		left.WriteString(fmt.Sprintf("%s  %s\n\n", m.user.Username, m.planLabel()))
		for i, item := range m.menuItems() {
			line := "  " + item + "  "
			if i == m.menuIndex {
				line = tuiMenuActive.Render("  " + item + "  ")
			} else {
				line = tuiMenuStyle.Render(line)
			}
			left.WriteString(line + "\n")
		}
		left.WriteString("\n" + tuiHelpStyle.Render(m.tr.Text("enter select, c create, r refresh, x stop relays, esc quit", "回车选择，c 创建，r 刷新，x 停止转发，Esc 退出")) + "\n")
		var right strings.Builder
		right.WriteString(tuiSubtle.Render(fmt.Sprintf("%s %d", m.tr.Text("running local relays", "本地运行隧道"), len(m.active))) + "\n\n")
		if len(m.active) == 0 {
			right.WriteString(tuiSubtle.Render(m.tr.Text("no local relay is running", "暂无本地运行的转发")) + "\n")
		}
		for _, active := range m.active {
			t := active.Tunnel
			right.WriteString(m.tunnelLine(t) + "\n")
		}
		if m.width > 0 && m.width < 96 {
			b.WriteString(m.panelWidth(m.tr.Text("Menu", "菜单"), left.String(), max(46, m.width-4)))
			b.WriteString("\n\n")
			b.WriteString(m.panelWidth(m.tr.Text("Active Tunnels", "活动隧道"), right.String(), max(46, m.width-4)))
		} else {
			b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top,
				m.panelWidth(m.tr.Text("Menu", "菜单"), left.String(), 34),
				"  ",
				m.panelWidth(m.tr.Text("Active Tunnels", "活动隧道"), right.String(), 64),
			))
		}
	case tuiStepCreate:
		var body strings.Builder
		for _, in := range m.createInputs {
			body.WriteString(in.View() + "\n")
		}
		protoLabel := tuiSubtle.Render(m.tr.Text("protocol", "协议"))
		if m.focus == 3 {
			protoLabel = tuiTitleStyle.Render(m.tr.Text("protocol", "协议"))
		}
		body.WriteString(fmt.Sprintf("%s  %s\n\n", protoLabel, protocolSegments(m.protocol)))
		nodeTitle := tuiSubtle.Render(m.tr.Text("node", "节点"))
		if m.focus == 4 {
			nodeTitle = tuiTitleStyle.Render(m.tr.Text("node", "节点"))
		}
		body.WriteString(nodeTitle + "\n")
		for i, n := range m.probed {
			body.WriteString(m.nodeLine(i, n) + "\n")
		}
		body.WriteString("\n" + tuiHelpStyle.Render(m.tr.Text("tab switch fields, left/right choose protocol, up/down choose node, enter create, esc back", "Tab 切换，左右键选择协议，上下键选择节点，回车创建，Esc 返回")) + "\n")
		b.WriteString(m.panel(m.tr.Text("Create Tunnel", "创建隧道"), body.String()))
	case tuiStepRedeem:
		body := m.redeemInput.View() + "\n\n" + tuiHelpStyle.Render(m.tr.Text("enter redeem, esc back", "回车兑换，Esc 返回")) + "\n"
		b.WriteString(m.panel(m.tr.Text("Redeem Card", "兑换卡密"), body))
	}
	return b.String()
}

func (m tuiModel) statusLine() string {
	return tuiChipStyle.BorderForeground(tuiAccent).Render("●") + " " + m.status
}

func (m tuiModel) panel(title, body string) string {
	width := 76
	if m.width > 0 && m.width < 92 {
		width = max(46, m.width-4)
	}
	return m.panelWidth(title, body, width)
}

func (m tuiModel) panelWidth(title, body string, width int) string {
	header := tuiTitleStyle.Render(title)
	return tuiPanelStyle.Width(width).Render(header + "\n\n" + strings.TrimRight(body, "\n"))
}

func (m tuiModel) planLabel() string {
	if m.user.PlanID == "" {
		return tuiChipStyle.Render(m.tr.Text("no plan", "未开通套餐"))
	}
	return tuiActiveChip.Render(m.user.PlanID)
}

func (m tuiModel) tunnelLine(t proto.TunnelInfo) string {
	public := fmt.Sprintf("%s:%d", t.PublicHost, t.ExternalPort)
	return fmt.Sprintf("%s %s\n  %s %s %s",
		tuiActiveChip.Render(strings.ToUpper(t.Protocol)),
		public,
		tuiSubtle.Render(t.TunnelID),
		t.TargetAddr,
		tuiSubtle.Render(formatRate(t.RateLimitBPS)),
	)
}

func (m tuiModel) nodeLine(i int, n probedNode) string {
	prefix := "  "
	if i == m.selectedNode {
		prefix = tuiActiveChip.Render(">")
	}
	if n.Err != nil {
		return fmt.Sprintf("%s %s %s %s", prefix, tuiSubtle.Render(n.Node.NodeID), n.Node.Addr, lipgloss.NewStyle().Foreground(tuiDanger).Render(m.tr.Text("unreachable", "不可达")))
	}
	latStyle := lipgloss.NewStyle().Foreground(tuiAccent)
	if n.Latency > 200*time.Millisecond {
		latStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	}
	return fmt.Sprintf("%s %s %s %s", prefix, n.Node.NodeID, tuiSubtle.Render(n.Node.Addr), latStyle.Render(n.Latency.String()))
}

func protocolSegments(selected int) string {
	tcp := tuiSegment.Render("TCP")
	udp := tuiSegment.Render("UDP")
	if selected == 0 {
		tcp = tuiSegmentOn.Render("TCP")
	} else {
		udp = tuiSegmentOn.Render("UDP")
	}
	return tcp + " " + udp
}

func formatRate(v int64) string {
	if v <= 0 {
		return "unlimited"
	}
	return fmt.Sprintf("%d B/s", v)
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
