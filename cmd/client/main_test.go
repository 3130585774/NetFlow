package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/3130585774/netflow/pkg/proto"
)

func TestResolveNodeTransport(t *testing.T) {
	node := proto.NodeInfo{
		NodeID:    "n1",
		Addr:      "10.0.0.1:19100",
		Transport: "tcp",
		TransportAddrs: map[string]string{
			"tcp":   "10.0.0.1:19100",
			"https": "10.0.0.1:19443",
			"quic":  "10.0.0.1:19444",
		},
	}
	tr, addr := resolveNodeTransport(node, "auto")
	if tr != "tcp" || addr != "10.0.0.1:19100" {
		t.Fatalf("auto got (%s, %s)", tr, addr)
	}
	tr, addr = resolveNodeTransport(node, "quic")
	if tr != "quic" || addr != "10.0.0.1:19444" {
		t.Fatalf("quic got (%s, %s)", tr, addr)
	}
	tr, addr = resolveNodeTransport(node, "https")
	if tr != "https" || addr != "10.0.0.1:19443" {
		t.Fatalf("https got (%s, %s)", tr, addr)
	}
}

func TestPublicAddrStripsExistingPort(t *testing.T) {
	if got := publicAddr("127.0.0.1:19100", 20000); got != "127.0.0.1:20000" {
		t.Fatalf("got %q want 127.0.0.1:20000", got)
	}
	if got := publicAddr("node.example.com", 20000); got != "node.example.com:20000" {
		t.Fatalf("got %q want node.example.com:20000", got)
	}
}

func TestClientConfigAndSessionPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "client.yaml")
	err := os.WriteFile(cfgPath, []byte(`
center: "http://127.0.0.1:18000"
client_id: "gaming-pc"
transport: "quic"
pool: 6
max_pool: 48
tunnels:
  - name: "mc"
    protocol: "tcp"
    target: "127.0.0.1:25565"
  - name: "bedrock"
    protocol: "udp"
    target: "127.0.0.1:19132"
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NETFLOW_TOKEN", "env-tok-123")
	cfg, err := loadClientConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "env-tok-123" || cfg.Transport != "quic" || len(cfg.Tunnels) != 2 || cfg.MaxPool != 48 {
		t.Fatalf("unexpected client config: %+v", cfg)
	}

	sessPath := filepath.Join(dir, "nested", "session.json")
	if err := saveSession(sessPath, cfg.Center, "tok-xyz", proto.UserInfo{Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(sessPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 session file permissions, got %o", info.Mode().Perm())
	}
	loaded, err := loadSavedSession(sessPath, cfg.Center)
	if err != nil || loaded.Token != "tok-xyz" || loaded.User.Username != "alice" {
		t.Fatalf("unexpected loaded session: %+v err=%v", loaded, err)
	}
	if _, err := loadSavedSession(sessPath, "http://other:18000"); err == nil {
		t.Fatal("expected center mismatch to reject session")
	}
}
