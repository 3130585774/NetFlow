package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAppAppliesDefaults(t *testing.T) {
	cfg, err := LoadApp(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Center.Addr != ":18000" {
		t.Fatalf("unexpected center addr: %s", cfg.Center.Addr)
	}
	if cfg.Database.Host != "172.21.0.37" {
		t.Fatalf("unexpected database host: %s", cfg.Database.Host)
	}
	if cfg.Node.Transport != "tcp" {
		t.Fatalf("unexpected default transport: %s", cfg.Node.Transport)
	}
	if cfg.Redis.KeyPrefix != "netflow:" || cfg.Redis.NodeTTLSeconds != 35 {
		t.Fatalf("unexpected redis defaults: %+v", cfg.Redis)
	}
	if cfg.Payment.OrderTTLMinutes != 30 {
		t.Fatalf("unexpected payment defaults: %+v", cfg.Payment)
	}
}

func TestLoadAppRejectsInvalidPortRange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	err := os.WriteFile(path, []byte(`
center:
  port_start: 30000
  port_end: 20000
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadApp(path); err == nil {
		t.Fatal("expected invalid port range error")
	}
}

func TestLoadAppRejectsInvalidNodeAddr(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	err := os.WriteFile(path, []byte(`
node:
  node_addr: "127.0.0.1"
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadApp(path); err == nil {
		t.Fatal("expected invalid node_addr error")
	}
}

func TestLoadAppRejectsInvalidTransport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	err := os.WriteFile(path, []byte(`
node:
  transport: "wireguard"
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadApp(path); err == nil {
		t.Fatal("expected invalid transport error")
	}
}

func TestValidateProductionSecretsRejectsDefaults(t *testing.T) {
	cfg := DefaultApp()
	cfg.Security.RejectDefaultSecrets = true
	if err := cfg.ValidateProductionSecrets(); err == nil {
		t.Fatal("expected default secret rejection")
	}
	cfg.Center.AdminToken = "prod-admin-token"
	cfg.Center.AdminPassword = "prod-admin-password"
	cfg.Node.Token = "prod-node-token"
	cfg.Database.Password = "prod-db-password"
	if err := cfg.ValidateProductionSecrets(); err == nil {
		t.Fatal("expected default payment webhook secret rejection")
	}
	cfg.Payment.WebhookSecret = "prod-webhook-secret"
	if err := cfg.ValidateProductionSecrets(); err != nil {
		t.Fatalf("expected valid prod secrets, got %v", err)
	}
}

func TestLoadAppFromEnvWithoutConfigFile(t *testing.T) {
	t.Setenv("NETFLOW_NODE_CENTER", "https://center.example.com")
	t.Setenv("NETFLOW_NODE_ID", "node-hk-1")
	t.Setenv("NETFLOW_NODE_ADDR", "1.2.3.4:19100")
	t.Setenv("NETFLOW_NODE_PUBLIC_DOMAIN", "hk1.example.com")
	t.Setenv("NETFLOW_NODE_REGION", "hk")
	t.Setenv("NETFLOW_NODE_TENANT_ID", "vip")
	t.Setenv("NETFLOW_NODE_TRANSPORT", "quic")
	t.Setenv("NETFLOW_NODE_HTTPS_LISTEN", ":19443")
	t.Setenv("NETFLOW_NODE_QUIC_LISTEN", ":19444")
	t.Setenv("NETFLOW_NODE_PORT_START", "21000")
	t.Setenv("NETFLOW_NODE_PORT_END", "22000")
	t.Setenv("NETFLOW_NODE_TOKEN", "prod-node-secret")
	t.Setenv("NETFLOW_REJECT_DEFAULT_SECRETS", "true")

	cfg, err := LoadApp(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Node.Center != "https://center.example.com" || cfg.Node.NodeID != "node-hk-1" || cfg.Node.Transport != "quic" || cfg.Node.PortStart != 21000 || cfg.Node.PortEnd != 22000 || cfg.Node.TenantID != "vip" {
		t.Fatalf("unexpected env-loaded node config: %+v", cfg.Node)
	}
	// Standalone node secret check must pass even when center/db defaults are untouched.
	if err := cfg.ValidateNodeProductionSecrets(); err != nil {
		t.Fatalf("expected node prod secret check to pass, got %v", err)
	}
}

func TestRoleSpecificConfigIsolation(t *testing.T) {
	// Node config must succeed even when center/database sections in YAML are invalid.
	nodeYAML := filepath.Join(t.TempDir(), "node.yaml")
	if err := os.WriteFile(nodeYAML, []byte(`
center:
  port_start: 30000
  port_end: 20000
database:
  port: "not-a-number"
node:
  center: "https://center.example.com"
  node_id: "node-only-1"
  node_addr: "1.2.3.4:19100"
  token: "prod-node-secret"
security:
  reject_default_secrets: true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	nc, err := LoadNode(nodeYAML)
	if err != nil {
		t.Fatalf("LoadNode should ignore invalid center/database sections: %v", err)
	}
	if err := nc.ValidateProductionSecrets(); err != nil {
		t.Fatalf("ValidateProductionSecrets failed for standalone node: %v", err)
	}

	// Center config must succeed even when node section in YAML is invalid.
	centerYAML := filepath.Join(t.TempDir(), "center.yaml")
	if err := os.WriteFile(centerYAML, []byte(`
node:
  transport: "invalid-ignored-by-center"
  node_addr: "missing-port"
center:
  addr: ":18000"
  admin_token: "prod-admin-tok"
  admin_user: "admin"
  admin_password: "prod-password"
database:
  password: "prod-db-password"
payment:
  webhook_secret: "prod-whsec"
security:
  reject_default_secrets: true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cc, err := LoadCenter(centerYAML)
	if err != nil {
		t.Fatalf("LoadCenter should ignore invalid node section: %v", err)
	}
	if err := cc.ValidateProductionSecrets(); err != nil {
		t.Fatalf("ValidateProductionSecrets failed for standalone center: %v", err)
	}
}
