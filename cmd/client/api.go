package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/i18n"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/transport"
)

var apiHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	},
}

type probedNode struct {
	Node          proto.NodeInfo
	TransportName string
	DialAddr      string
	Latency       time.Duration
	Err           error
}

type dialOptions struct {
	PreferredTransport string
	TLSConfig          *tls.Config
	MaxPool            int
}

func resolveNodeTransport(node proto.NodeInfo, preferred string) (string, string) {
	preferred = strings.ToLower(strings.TrimSpace(preferred))
	if preferred != "" && preferred != "auto" {
		if addr := node.TransportAddrs[preferred]; addr != "" {
			return preferred, addr
		}
		if strings.EqualFold(node.Transport, preferred) && node.Addr != "" {
			return preferred, node.Addr
		}
	}
	primary := strings.ToLower(strings.TrimSpace(node.Transport))
	if primary == "" {
		primary = "tcp"
	}
	if addr := node.TransportAddrs[primary]; addr != "" {
		return primary, addr
	}
	for _, candidate := range []string{"quic", "https", "tcp"} {
		if addr := node.TransportAddrs[candidate]; addr != "" {
			return candidate, addr
		}
	}
	return primary, node.Addr
}

func login(center, username, password string) (proto.LoginResponse, error) {
	body, _ := json.Marshal(proto.LoginRequest{Username: username, Password: password})
	resp, err := apiHTTPClient.Post(center+"/api/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return proto.LoginResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var api proto.APIResponse
		_ = json.NewDecoder(resp.Body).Decode(&api)
		if api.Error != "" {
			return proto.LoginResponse{}, fmt.Errorf("login failed: %s", api.Error)
		}
		return proto.LoginResponse{}, fmt.Errorf("login failed: status=%d", resp.StatusCode)
	}
	var out proto.LoginResponse
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func fetchMe(center, token string) (proto.UserInfo, error) {
	req, _ := http.NewRequest(http.MethodGet, center+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := apiHTTPClient.Do(req)
	if err != nil {
		return proto.UserInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return proto.UserInfo{}, fmt.Errorf("session invalid: status=%d", resp.StatusCode)
	}
	var out proto.UserInfo
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func registerUser(center, username, password string) (proto.UserInfo, error) {
	body, _ := json.Marshal(proto.RegisterUserRequest{Username: username, Password: password})
	resp, err := apiHTTPClient.Post(center+"/api/auth/register", "application/json", bytes.NewReader(body))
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
	resp, err := apiHTTPClient.Do(req)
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
	resp, err := apiHTTPClient.Do(httpReq)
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

func closeTunnelRemote(center, token, tunnelID string) error {
	req, _ := http.NewRequest(http.MethodPost, center+"/api/tunnels/"+tunnelID+"/close", bytes.NewReader([]byte("{}")))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := apiHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("close tunnel failed: status=%d", resp.StatusCode)
	}
	return nil
}

func fetchNodes(center, token string) ([]proto.NodeInfo, error) {
	req, _ := http.NewRequest(http.MethodGet, center+"/api/nodes/available", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := apiHTTPClient.Do(req)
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
	resp, err := apiHTTPClient.Do(req)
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

// probeNodes tests connectivity and latency across all candidate nodes in
// parallel so unreachable nodes do not serialize latency discovery.
func probeNodes(nodes []proto.NodeInfo, opts dialOptions) []probedNode {
	out := make([]probedNode, len(nodes))
	var wg sync.WaitGroup
	for i, n := range nodes {
		wg.Add(1)
		go func(idx int, node proto.NodeInfo) {
			defer wg.Done()
			trName, dialAddr := resolveNodeTransport(node, opts.PreferredTransport)
			if node.Status != "" && node.Status != "online" {
				out[idx] = probedNode{Node: node, TransportName: trName, DialAddr: dialAddr, Err: fmt.Errorf("%s", node.Status)}
				return
			}
			plugin, err := transport.Get(trName)
			if err != nil {
				out[idx] = probedNode{Node: node, TransportName: trName, DialAddr: dialAddr, Err: err}
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			start := time.Now()
			conn, err := plugin.Dial(ctx, dialAddr, opts.TLSConfig)
			lat := time.Since(start)
			cancel()
			if conn != nil {
				_ = conn.Close()
			}
			out[idx] = probedNode{Node: node, TransportName: trName, DialAddr: dialAddr, Latency: lat, Err: err}
		}(i, n)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Err == nil) != (out[j].Err == nil) {
			return out[i].Err == nil
		}
		return out[i].Latency < out[j].Latency
	})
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
			fmt.Printf("- %s [%s %s]: %s (%v)\n", n.Node.NodeID, n.TransportName, n.DialAddr, tr.Text("unreachable", "不可达"), n.Err)
			continue
		}
		fmt.Printf("- %s [%s %s]: %s\n", n.Node.NodeID, n.TransportName, n.DialAddr, n.Latency)
	}
}

func nodeByID(nodes []proto.NodeInfo, id string) proto.NodeInfo {
	for _, n := range nodes {
		if n.NodeID == id {
			return n
		}
	}
	return proto.NodeInfo{}
}

func publicAddr(hostOrAddr string, port int) string {
	host, _, err := net.SplitHostPort(hostOrAddr)
	if err != nil || host == "" {
		host = hostOrAddr
	}
	return net.JoinHostPort(host, fmt.Sprintf("%d", port))
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f PB", v/1024)
}
