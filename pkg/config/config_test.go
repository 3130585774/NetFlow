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

func TestValidateProductionSecretsRejectsDefaults(t *testing.T) {
	cfg := DefaultApp()
	cfg.Security.RejectDefaultSecrets = true
	if err := cfg.ValidateProductionSecrets(); err == nil {
		t.Fatal("expected default secret rejection")
	}
}
