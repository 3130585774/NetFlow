package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/i18n"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var tuiTransports = []string{"auto", "tcp", "https", "quic"}

type tuiTickMsg time.Time

type activeTunnel struct {
	Tunnel    proto.TunnelInfo
	Transport string
	Relay     *TunnelRelay
	Cancel    context.CancelFunc
}

type tuiModel struct {
	center       string
	sessionPath  string
	tr           i18n.T
	opts         dialOptions
	step         int
	width        int
	loginInputs  []textinput.Model
	createInputs []textinput.Model
	redeemInput  textinput.Model
	focus        int
	menuIndex    int
	protocol     int
	transportIdx int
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

func newTUIModel(center, sessionPath string, tr i18n.T, opts dialOptions) tuiModel {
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
	trIdx := 0
	for i, name := range tuiTransports {
		if name == opts.PreferredTransport {
			trIdx = i
			break
		}
	}
	m := tuiModel{
		center:       center,
		sessionPath:  sessionPath,
		tr:           tr,
		opts:         opts,
		loginInputs:  loginInputs,
		createInputs: createInputs,
		redeemInput:  redeemInput,
		transportIdx: trIdx,
		selectedNode: -1,
		status:       tr.Text("login to NetFlow center", "登录 NetFlow 中心端"),
	}
	// Restore saved session seamlessly if still valid.
	if saved, err := loadSavedSession(sessionPath, center); err == nil {
		if user, err := fetchMe(center, saved.Token); err == nil {
			m.token = saved.Token
			m.user = user
			m.step = tuiStepDashboard
			m.refreshAfterLogin()
			m.status = tr.Text("session restored", "已自动恢复登录会话")
		}
	}
	return m
}

func tuiTickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tuiTickMsg(t) })
}

func (m tuiModel) Init() tea.Cmd { return tea.Batch(textinput.Blink, tuiTickCmd()) }

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tuiTickMsg:
		return m, tuiTickCmd()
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
			if m.step == tuiStepCreate && m.focus == 5 {
				m.selectedNode = m.prevReachableNode(m.selectedNode)
				return m, nil
			}
		case "down", "j":
			if m.step == tuiStepDashboard {
				m.menuIndex = (m.menuIndex + 1) % len(m.menuItems())
				return m, nil
			}
			if m.step == tuiStepCreate && m.focus == 5 {
				m.selectedNode = m.nextReachableNode(m.selectedNode)
				return m, nil
			}
		case "left", "right", " ":
			if m.step == tuiStepCreate && m.focus == 3 {
				m.protocol = 1 - m.protocol
				return m, nil
			}
			if m.step == tuiStepCreate && m.focus == 4 {
				if msg.String() == "left" {
					m.transportIdx = (m.transportIdx - 1 + len(tuiTransports)) % len(tuiTransports)
				} else {
					m.transportIdx = (m.transportIdx + 1) % len(tuiTransports)
				}
				m.opts.PreferredTransport = tuiTransports[m.transportIdx]
				m.probed = probeNodes(m.nodes, m.opts)
				m.selectedNode = firstReachableNode(m.probed)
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
					m.focus = 5
				}
			} else {
				m.focus = (m.focus + 1) % 6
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
		_ = saveSession(m.sessionPath, m.center, out.Token, out.User)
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
			m.active = nil
			clearSession(m.sessionPath)
			m.token = ""
			m.step = tuiStepLogin
			m.focus = 0
			m.loginInputs[0].Focus()
			m.loginInputs[1].SetValue("")
			m.status = m.tr.Text("logged out", "已退出当前账号")
		case 4:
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
		t, err := createTunnel(m.center, m.token, proto.CreateTunnelRequest{
			ClientID:     m.createInputs[1].Value(),
			NodeID:       selected.Node.NodeID,
			Protocol:     m.protocolValue(),
			TargetAddr:   m.createInputs[0].Value(),
			ExternalPort: extPort,
		})
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		tr := &TunnelRelay{
			Tunnel:        t,
			TransportName: selected.TransportName,
			NodeAddr:      selected.DialAddr,
			TLSConfig:     m.opts.TLSConfig,
			Target:        t.TargetAddr,
			MinPool:       4,
			MaxPool:       max(16, m.opts.MaxPool),
		}
		go tr.Run(ctx)
		m.active = append(m.active, activeTunnel{Tunnel: t, Transport: selected.TransportName, Relay: tr, Cancel: cancel})
		m.tunnels = append([]proto.TunnelInfo{t}, m.tunnels...)
		m.step, m.focus, m.err = tuiStepDashboard, 0, ""
		m.status = fmt.Sprintf("%s: %s (%s)", m.tr.Text("tunnel running", "隧道运行中"), publicAddr(t.PublicHost, t.ExternalPort), selected.TransportName)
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
	if u, err := fetchMe(m.center, m.token); err == nil {
		m.user = u
	}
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
	m.probed = probeNodes(nodes, m.opts)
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
	m.status = m.tr.Text("fill target, choose protocol/transport/node, enter to create", "填写目标，选择协议/传输/节点，回车创建")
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
		m.tr.Text("logout", "切换账号"),
		m.tr.Text("quit", "退出"),
	}
}

func (m tuiModel) stopAll() {
	for _, active := range m.active {
		if active.Cancel != nil {
			active.Cancel()
		}
		if m.token != "" {
			_ = closeTunnelRemote(m.center, m.token, active.Tunnel.TunnelID)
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
		left.WriteString(fmt.Sprintf("%s  %s\n", m.user.Username, m.planLabel()))
		if m.user.TenantID != "" {
			left.WriteString(tuiSubtle.Render("tenant: "+m.user.TenantID) + "\n")
		}
		left.WriteString("\n")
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
			right.WriteString(m.tunnelLine(active) + "\n")
		}
		if m.width > 0 && m.width < 96 {
			b.WriteString(m.panelWidth(m.tr.Text("Menu", "菜单"), left.String(), max(46, m.width-4)))
			b.WriteString("\n\n")
			b.WriteString(m.panelWidth(m.tr.Text("Active Tunnels", "活动隧道"), right.String(), max(46, m.width-4)))
		} else {
			b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top,
				m.panelWidth(m.tr.Text("Menu", "菜单"), left.String(), 34),
				"  ",
				m.panelWidth(m.tr.Text("Active Tunnels", "活动隧道"), right.String(), 70),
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
		body.WriteString(fmt.Sprintf("%s  %s\n", protoLabel, protocolSegments(m.protocol)))

		trLabel := tuiSubtle.Render(m.tr.Text("transport", "传输"))
		if m.focus == 4 {
			trLabel = tuiTitleStyle.Render(m.tr.Text("transport", "传输"))
		}
		body.WriteString(fmt.Sprintf("%s  %s\n\n", trLabel, transportSegments(m.transportIdx)))

		nodeTitle := tuiSubtle.Render(m.tr.Text("node", "节点"))
		if m.focus == 5 {
			nodeTitle = tuiTitleStyle.Render(m.tr.Text("node", "节点"))
		}
		body.WriteString(nodeTitle + "\n")
		for i, n := range m.probed {
			body.WriteString(m.nodeLine(i, n) + "\n")
		}
		body.WriteString("\n" + tuiHelpStyle.Render(m.tr.Text("tab switch, left/right protocol & transport, up/down node, enter create, esc back", "Tab 切换，左右键选协议/传输，上下键选节点，回车创建，Esc 返回")) + "\n")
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
	width := 78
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

func (m tuiModel) tunnelLine(active activeTunnel) string {
	t := active.Tunnel
	public := publicAddr(t.PublicHost, t.ExternalPort)
	live := ""
	if active.Relay != nil {
		live = fmt.Sprintf("  conns=%d standby=%d rx=%s tx=%s",
			active.Relay.Stats.ActiveConns.Load(),
			active.Relay.Stats.StandbyConns.Load(),
			formatBytes(active.Relay.Stats.RxBytes.Load()),
			formatBytes(active.Relay.Stats.TxBytes.Load()),
		)
	}
	return fmt.Sprintf("%s %s %s\n  %s → %s %s\n%s",
		tuiActiveChip.Render(strings.ToUpper(t.Protocol)),
		tuiChipStyle.Render(strings.ToUpper(active.Transport)),
		public,
		tuiSubtle.Render(t.TunnelID),
		t.TargetAddr,
		tuiSubtle.Render(formatRate(t.RateLimitBPS)),
		tuiSubtle.Render(live),
	)
}

func (m tuiModel) nodeLine(i int, n probedNode) string {
	prefix := "  "
	if i == m.selectedNode {
		prefix = tuiActiveChip.Render(">")
	}
	if n.Err != nil {
		return fmt.Sprintf("%s %s [%s] %s %s", prefix, tuiSubtle.Render(n.Node.NodeID), n.TransportName, n.DialAddr, lipgloss.NewStyle().Foreground(tuiDanger).Render(m.tr.Text("unreachable", "不可达")))
	}
	latStyle := lipgloss.NewStyle().Foreground(tuiAccent)
	if n.Latency > 200*time.Millisecond {
		latStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	}
	return fmt.Sprintf("%s %s [%s] %s %s", prefix, n.Node.NodeID, n.TransportName, tuiSubtle.Render(n.DialAddr), latStyle.Render(n.Latency.String()))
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

func transportSegments(selected int) string {
	parts := make([]string, len(tuiTransports))
	for i, name := range tuiTransports {
		label := strings.ToUpper(name)
		if i == selected {
			parts[i] = tuiSegmentOn.Render(label)
		} else {
			parts[i] = tuiSegment.Render(label)
		}
	}
	return strings.Join(parts, " ")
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
