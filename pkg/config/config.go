package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type App struct {
	Center   Center   `yaml:"center"`
	Node     Node     `yaml:"node"`
	Database Database `yaml:"database"`
	Redis    Redis    `yaml:"redis"`
	Payment  Payment  `yaml:"payment"`
	Security Security `yaml:"security"`
}

type Center struct {
	Addr          string `yaml:"addr"`
	AdminToken    string `yaml:"admin_token"`
	AdminUser     string `yaml:"admin_user"`
	AdminPassword string `yaml:"admin_password"`
	PortStart     int    `yaml:"port_start"`
	PortEnd       int    `yaml:"port_end"`
	MetricsToken  string `yaml:"metrics_token"`
}

type Database struct {
	DSN            string `yaml:"dsn"`
	Host           string `yaml:"host"`
	Port           string `yaml:"port"`
	User           string `yaml:"user"`
	Password       string `yaml:"password"`
	Name           string `yaml:"name"`
	SSLMode        string `yaml:"sslmode"`
	ConnectTimeout string `yaml:"connect_timeout"`
}

type Redis struct {
	Enabled           bool   `yaml:"enabled"`
	Addr              string `yaml:"addr"`
	Password          string `yaml:"password"`
	DB                int    `yaml:"db"`
	KeyPrefix         string `yaml:"key_prefix"`
	NodeTTLSeconds    int    `yaml:"node_ttl_seconds"`
	MetricsTTLSeconds int    `yaml:"metrics_ttl_seconds"`
}

type Payment struct {
	WebhookSecret   string `yaml:"webhook_secret"`
	CallbackBaseURL string `yaml:"callback_base_url"`
	OrderTTLMinutes int    `yaml:"order_ttl_minutes"`
}

type Node struct {
	Center        string `yaml:"center"`
	NodeID        string `yaml:"node_id"`
	NodeAddr      string `yaml:"node_addr"`
	PublicDomain  string `yaml:"public_domain"`
	Region        string `yaml:"region"`
	TenantID      string `yaml:"tenant_id"`
	Transport     string `yaml:"transport"`
	TunnelListen  string `yaml:"tunnel_listen"`
	HTTPSListen   string `yaml:"https_listen"`
	HTTPSAddr     string `yaml:"https_addr"`
	QUICListen    string `yaml:"quic_listen"`
	QUICAddr      string `yaml:"quic_addr"`
	TLSCert       string `yaml:"tls_cert"`
	TLSKey        string `yaml:"tls_key"`
	MetricsListen string `yaml:"metrics_listen"`
	PortStart     int    `yaml:"port_start"`
	PortEnd       int    `yaml:"port_end"`
	Token         string `yaml:"token"`
}

type Security struct {
	RejectDefaultSecrets bool `yaml:"reject_default_secrets"`
}

func DefaultApp() App {
	return App{
		Center: Center{
			Addr:          ":18000",
			AdminToken:    "change-me",
			AdminUser:     "admin",
			AdminPassword: "admin",
			PortStart:     20000,
			PortEnd:       30000,
		},
		Node: Node{
			Center:       "http://127.0.0.1:18000",
			NodeID:       "node-1",
			NodeAddr:     "127.0.0.1:19100",
			PublicDomain: "",
			Region:       "default",
			Transport:    "tcp",
			TunnelListen: ":19100",
			PortStart:    20000,
			PortEnd:      30000,
			Token:        "change-me",
		},
		Database: Database{
			Host:           "172.21.0.37",
			Port:           "5433",
			User:           "housevhub",
			Password:       "housevhub",
			Name:           "housevhub",
			SSLMode:        "disable",
			ConnectTimeout: "5",
		},
		Redis: Redis{
			Enabled:           false,
			Addr:              "127.0.0.1:6379",
			KeyPrefix:         "netflow:",
			NodeTTLSeconds:    35,
			MetricsTTLSeconds: 300,
		},
		Payment: Payment{
			WebhookSecret:   "change-me-webhook",
			CallbackBaseURL: "http://127.0.0.1:18000",
			OrderTTLMinutes: 30,
		},
	}
}

func LoadApp(path string) (App, error) {
	cfg := DefaultApp()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return cfg, err
		}
		if err == nil {
			if err := yaml.Unmarshal(b, &cfg); err != nil {
				return cfg, err
			}
		}
	}
	cfg.applyEnv()
	cfg.applyDefaults()
	return cfg, cfg.Validate()
}

// applyEnv overrides configuration values from NETFLOW_* environment variables,
// enabling zero-config-file container deployments (defaults < YAML < env).
func (c *App) applyEnv() {
	setStr := func(dst *string, keys ...string) {
		for _, k := range keys {
			if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
				*dst = strings.TrimSpace(v)
				return
			}
		}
	}
	setInt := func(dst *int, keys ...string) {
		for _, k := range keys {
			if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					*dst = n
					return
				}
			}
		}
	}
	setBool := func(dst *bool, keys ...string) {
		for _, k := range keys {
			if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
				if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
					*dst = b
					return
				}
			}
		}
	}

	// Center
	setStr(&c.Center.Addr, "NETFLOW_CENTER_ADDR")
	setStr(&c.Center.AdminToken, "NETFLOW_CENTER_ADMIN_TOKEN", "NETFLOW_ADMIN_TOKEN")
	setStr(&c.Center.AdminUser, "NETFLOW_CENTER_ADMIN_USER", "NETFLOW_ADMIN_USER")
	setStr(&c.Center.AdminPassword, "NETFLOW_CENTER_ADMIN_PASSWORD", "NETFLOW_ADMIN_PASSWORD")
	setInt(&c.Center.PortStart, "NETFLOW_CENTER_PORT_START")
	setInt(&c.Center.PortEnd, "NETFLOW_CENTER_PORT_END")
	setStr(&c.Center.MetricsToken, "NETFLOW_CENTER_METRICS_TOKEN", "NETFLOW_METRICS_TOKEN")

	// Database
	setStr(&c.Database.DSN, "NETFLOW_DB_DSN", "DATABASE_URL")
	setStr(&c.Database.Host, "NETFLOW_DB_HOST")
	setStr(&c.Database.Port, "NETFLOW_DB_PORT")
	setStr(&c.Database.User, "NETFLOW_DB_USER")
	setStr(&c.Database.Password, "NETFLOW_DB_PASSWORD")
	setStr(&c.Database.Name, "NETFLOW_DB_NAME")
	setStr(&c.Database.SSLMode, "NETFLOW_DB_SSLMODE")
	setStr(&c.Database.ConnectTimeout, "NETFLOW_DB_CONNECT_TIMEOUT")

	// Redis
	setBool(&c.Redis.Enabled, "NETFLOW_REDIS_ENABLED")
	setStr(&c.Redis.Addr, "NETFLOW_REDIS_ADDR")
	setStr(&c.Redis.Password, "NETFLOW_REDIS_PASSWORD")
	setInt(&c.Redis.DB, "NETFLOW_REDIS_DB")
	setStr(&c.Redis.KeyPrefix, "NETFLOW_REDIS_KEY_PREFIX")
	setInt(&c.Redis.NodeTTLSeconds, "NETFLOW_REDIS_NODE_TTL_SECONDS")
	setInt(&c.Redis.MetricsTTLSeconds, "NETFLOW_REDIS_METRICS_TTL_SECONDS")

	// Payment
	setStr(&c.Payment.WebhookSecret, "NETFLOW_PAYMENT_WEBHOOK_SECRET")
	setStr(&c.Payment.CallbackBaseURL, "NETFLOW_PAYMENT_CALLBACK_BASE_URL")
	setInt(&c.Payment.OrderTTLMinutes, "NETFLOW_PAYMENT_ORDER_TTL_MINUTES")

	// Node
	setStr(&c.Node.Center, "NETFLOW_NODE_CENTER", "NETFLOW_CENTER")
	setStr(&c.Node.NodeID, "NETFLOW_NODE_ID")
	setStr(&c.Node.NodeAddr, "NETFLOW_NODE_ADDR")
	setStr(&c.Node.PublicDomain, "NETFLOW_NODE_PUBLIC_DOMAIN")
	setStr(&c.Node.Region, "NETFLOW_NODE_REGION")
	setStr(&c.Node.TenantID, "NETFLOW_NODE_TENANT_ID")
	setStr(&c.Node.Transport, "NETFLOW_NODE_TRANSPORT")
	setStr(&c.Node.TunnelListen, "NETFLOW_NODE_TUNNEL_LISTEN")
	setStr(&c.Node.HTTPSListen, "NETFLOW_NODE_HTTPS_LISTEN")
	setStr(&c.Node.HTTPSAddr, "NETFLOW_NODE_HTTPS_ADDR")
	setStr(&c.Node.QUICListen, "NETFLOW_NODE_QUIC_LISTEN")
	setStr(&c.Node.QUICAddr, "NETFLOW_NODE_QUIC_ADDR")
	setStr(&c.Node.TLSCert, "NETFLOW_NODE_TLS_CERT")
	setStr(&c.Node.TLSKey, "NETFLOW_NODE_TLS_KEY")
	setStr(&c.Node.MetricsListen, "NETFLOW_NODE_METRICS_LISTEN")
	setInt(&c.Node.PortStart, "NETFLOW_NODE_PORT_START")
	setInt(&c.Node.PortEnd, "NETFLOW_NODE_PORT_END")
	setStr(&c.Node.Token, "NETFLOW_NODE_TOKEN")

	// Security
	setBool(&c.Security.RejectDefaultSecrets, "NETFLOW_REJECT_DEFAULT_SECRETS")
}

func (c *App) applyDefaults() {
	def := DefaultApp()
	if c.Center.Addr == "" {
		c.Center.Addr = def.Center.Addr
	}
	if c.Center.AdminToken == "" {
		c.Center.AdminToken = def.Center.AdminToken
	}
	if c.Center.AdminUser == "" {
		c.Center.AdminUser = def.Center.AdminUser
	}
	if c.Center.AdminPassword == "" {
		c.Center.AdminPassword = def.Center.AdminPassword
	}
	if c.Center.PortStart == 0 {
		c.Center.PortStart = def.Center.PortStart
	}
	if c.Center.PortEnd == 0 {
		c.Center.PortEnd = def.Center.PortEnd
	}
	if c.Node.Center == "" {
		c.Node.Center = def.Node.Center
	}
	if c.Node.NodeID == "" {
		c.Node.NodeID = def.Node.NodeID
	}
	if c.Node.NodeAddr == "" {
		c.Node.NodeAddr = def.Node.NodeAddr
	}
	if c.Node.Region == "" {
		c.Node.Region = def.Node.Region
	}
	if c.Node.Transport == "" {
		c.Node.Transport = def.Node.Transport
	} else {
		c.Node.Transport = strings.ToLower(strings.TrimSpace(c.Node.Transport))
	}
	if c.Node.TunnelListen == "" {
		c.Node.TunnelListen = def.Node.TunnelListen
	}
	if c.Node.PortStart == 0 {
		c.Node.PortStart = def.Node.PortStart
	}
	if c.Node.PortEnd == 0 {
		c.Node.PortEnd = def.Node.PortEnd
	}
	if c.Node.Token == "" {
		c.Node.Token = def.Node.Token
	}
	if c.Database.Host == "" {
		c.Database.Host = def.Database.Host
	}
	if c.Database.Port == "" {
		c.Database.Port = def.Database.Port
	}
	if c.Database.User == "" {
		c.Database.User = def.Database.User
	}
	if c.Database.Password == "" {
		c.Database.Password = def.Database.Password
	}
	if c.Database.Name == "" {
		c.Database.Name = def.Database.Name
	}
	if c.Database.SSLMode == "" {
		c.Database.SSLMode = def.Database.SSLMode
	}
	if c.Database.ConnectTimeout == "" {
		c.Database.ConnectTimeout = def.Database.ConnectTimeout
	}
	if c.Redis.Addr == "" {
		c.Redis.Addr = def.Redis.Addr
	}
	if c.Redis.KeyPrefix == "" {
		c.Redis.KeyPrefix = def.Redis.KeyPrefix
	}
	if c.Redis.NodeTTLSeconds == 0 {
		c.Redis.NodeTTLSeconds = def.Redis.NodeTTLSeconds
	}
	if c.Redis.MetricsTTLSeconds == 0 {
		c.Redis.MetricsTTLSeconds = def.Redis.MetricsTTLSeconds
	}
	if c.Payment.WebhookSecret == "" {
		c.Payment.WebhookSecret = def.Payment.WebhookSecret
	}
	if c.Payment.CallbackBaseURL == "" {
		c.Payment.CallbackBaseURL = def.Payment.CallbackBaseURL
	}
	if c.Payment.OrderTTLMinutes == 0 {
		c.Payment.OrderTTLMinutes = def.Payment.OrderTTLMinutes
	}
}

func (c App) Validate() error {
	if err := validatePortRange("center", c.Center.PortStart, c.Center.PortEnd); err != nil {
		return err
	}
	if c.Center.Addr == "" {
		return errors.New("center.addr is required")
	}
	if c.Center.AdminToken == "" {
		return errors.New("center.admin_token is required")
	}
	if c.Center.AdminUser == "" || c.Center.AdminPassword == "" {
		return errors.New("center.admin_user and center.admin_password are required")
	}
	if c.Database.DSN == "" {
		if c.Database.Host == "" || c.Database.Port == "" || c.Database.User == "" || c.Database.Name == "" {
			return errors.New("database host, port, user, and name are required when database.dsn is empty")
		}
		if _, err := strconv.Atoi(c.Database.Port); err != nil {
			return fmt.Errorf("database.port must be numeric: %w", err)
		}
	}
	if c.Node.Center == "" {
		return errors.New("node.center is required")
	}
	if _, err := url.ParseRequestURI(c.Node.Center); err != nil {
		return fmt.Errorf("node.center must be a valid URL: %w", err)
	}
	if c.Node.NodeID == "" {
		return errors.New("node.node_id is required")
	}
	switch c.Node.Transport {
	case "tcp", "https", "quic":
	default:
		return errors.New("node.transport must be tcp, https, or quic")
	}
	if _, _, err := net.SplitHostPort(c.Node.NodeAddr); err != nil {
		return fmt.Errorf("node.node_addr must be host:port: %w", err)
	}
	if _, _, err := net.SplitHostPort(c.Node.TunnelListen); err != nil {
		return fmt.Errorf("node.tunnel_listen must be host:port or :port: %w", err)
	}
	for field, addr := range map[string]string{
		"node.https_listen":   c.Node.HTTPSListen,
		"node.https_addr":     c.Node.HTTPSAddr,
		"node.quic_listen":    c.Node.QUICListen,
		"node.quic_addr":      c.Node.QUICAddr,
		"node.metrics_listen": c.Node.MetricsListen,
	} {
		if addr != "" {
			if _, _, err := net.SplitHostPort(addr); err != nil {
				return fmt.Errorf("%s must be host:port or :port: %w", field, err)
			}
		}
	}
	if err := validatePortRange("node", c.Node.PortStart, c.Node.PortEnd); err != nil {
		return err
	}
	if c.Node.Token == "" {
		return errors.New("node.token is required")
	}
	if c.Redis.Enabled {
		if _, _, err := net.SplitHostPort(c.Redis.Addr); err != nil {
			return fmt.Errorf("redis.addr must be host:port: %w", err)
		}
	}
	if c.Redis.NodeTTLSeconds < 5 {
		return errors.New("redis.node_ttl_seconds must be >= 5")
	}
	if c.Redis.MetricsTTLSeconds < 10 {
		return errors.New("redis.metrics_ttl_seconds must be >= 10")
	}
	if c.Payment.OrderTTLMinutes < 1 {
		return errors.New("payment.order_ttl_minutes must be >= 1")
	}
	return nil
}

func (c App) ValidateProductionSecrets() error {
	if err := c.ValidateCenterProductionSecrets(); err != nil {
		return err
	}
	return c.ValidateNodeProductionSecrets()
}

func (c App) ValidateCenterProductionSecrets() error {
	if !c.Security.RejectDefaultSecrets {
		return nil
	}
	if c.Center.AdminToken == "change-me" {
		return errors.New("center.admin_token must be changed when security.reject_default_secrets is true")
	}
	if c.Center.AdminUser == "admin" && c.Center.AdminPassword == "admin" {
		return errors.New("center.admin_password must be changed when security.reject_default_secrets is true")
	}
	if c.Database.Password == "housevhub" && c.Database.DSN == "" {
		return errors.New("database.password must be changed when security.reject_default_secrets is true")
	}
	if c.Payment.WebhookSecret == "change-me-webhook" {
		return errors.New("payment.webhook_secret must be changed when security.reject_default_secrets is true")
	}
	return nil
}

func (c App) ValidateNodeProductionSecrets() error {
	if !c.Security.RejectDefaultSecrets {
		return nil
	}
	if c.Node.Token == "change-me" {
		return errors.New("node.token must be changed when security.reject_default_secrets is true")
	}
	return nil
}

func validatePortRange(section string, start, end int) error {
	if start < 1 || start > 65535 || end < 1 || end > 65535 {
		return fmt.Errorf("%s port range must be within 1-65535", section)
	}
	if start > end {
		return fmt.Errorf("%s port_start must be <= port_end", section)
	}
	return nil
}

func Env(key, def string) string {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	return v
}

func EnvInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return i
}
