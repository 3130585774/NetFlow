package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/3130585774/netflow/pkg/proto"
	"gopkg.in/yaml.v3"
)

type ClientConfig struct {
	Center      string            `yaml:"center"`
	Username    string            `yaml:"username"`
	Password    string            `yaml:"password"`
	Token       string            `yaml:"token"`
	ClientID    string            `yaml:"client_id"`
	Transport   string            `yaml:"transport"`
	TLSCA       string            `yaml:"tls_ca"`
	TLSInsecure bool              `yaml:"tls_insecure"`
	Pool        int               `yaml:"pool"`
	MaxPool     int               `yaml:"max_pool"`
	Tunnels     []TunnelSpecEntry `yaml:"tunnels"`
}

type TunnelSpecEntry struct {
	Name         string `yaml:"name"`
	NodeID       string `yaml:"node_id"`
	Protocol     string `yaml:"protocol"`
	Target       string `yaml:"target"`
	ExternalPort int    `yaml:"external_port"`
	Transport    string `yaml:"transport"`
}

func loadClientConfig(path string) (ClientConfig, error) {
	cfg := ClientConfig{
		Center:    "http://127.0.0.1:18000",
		ClientID:  "client-1",
		Transport: "auto",
		Pool:      4,
		MaxPool:   32,
	}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return cfg, err
		}
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return cfg, err
		}
	}
	// Apply environment variable overrides so credentials need not appear on CLI.
	if v := strings.TrimSpace(os.Getenv("NETFLOW_CENTER")); v != "" {
		cfg.Center = v
	}
	if v := strings.TrimSpace(os.Getenv("NETFLOW_TOKEN")); v != "" {
		cfg.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("NETFLOW_USERNAME")); v != "" {
		cfg.Username = v
	}
	if v := os.Getenv("NETFLOW_PASSWORD"); v != "" {
		cfg.Password = v
	}
	if v := strings.TrimSpace(os.Getenv("NETFLOW_TRANSPORT")); v != "" {
		cfg.Transport = v
	}
	if cfg.Pool <= 0 {
		cfg.Pool = 4
	}
	if cfg.MaxPool < cfg.Pool {
		cfg.MaxPool = cfg.Pool * 4
	}
	if cfg.ClientID == "" {
		cfg.ClientID = "client-1"
	}
	if cfg.Transport == "" {
		cfg.Transport = "auto"
	}
	return cfg, nil
}

type savedSession struct {
	Center string         `json:"center"`
	Token  string         `json:"token"`
	User   proto.UserInfo `json:"user"`
}

func defaultSessionPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".netflow", "session.json")
}

func loadSavedSession(path, center string) (savedSession, error) {
	if path == "" {
		return savedSession{}, errors.New("no session path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return savedSession{}, err
	}
	var s savedSession
	if err := json.Unmarshal(raw, &s); err != nil {
		return savedSession{}, err
	}
	if strings.TrimRight(s.Center, "/") != strings.TrimRight(center, "/") || s.Token == "" {
		return savedSession{}, errors.New("session does not match center")
	}
	return s, nil
}

func saveSession(path, center, token string, user proto.UserInfo) error {
	if path == "" || token == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(savedSession{Center: center, Token: token, User: user}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func clearSession(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
