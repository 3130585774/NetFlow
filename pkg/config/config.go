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

// CenterConfig holds only the configuration sections required by cmd/center.
type CenterConfig struct {
	Center   Center   `yaml:"center"`
	Database Database `yaml:"database"`
	Redis    Redis    `yaml:"redis"`
	Payment  Payment  `yaml:"payment"`
	Security Security `yaml:"security"`
}

// NodeConfig holds only the configuration sections required by cmd/node.
type NodeConfig struct {
	Node     Node     `yaml:"node"`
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

func DefaultCenter() CenterConfig {
	return CenterConfig{
		Center: Center{
			Addr:          ":18000",
			AdminToken:    "change-me",
			AdminUser:     "admin",
			AdminPassword: "admin",
			PortStart:     20000,
			PortEnd:       30000,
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

func DefaultNode() NodeConfig {
	return NodeConfig{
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
	}
}

func DefaultApp() App {
	cc := DefaultCenter()
	nc := DefaultNode()
	return App{
		Center:   cc.Center,
		Node:     nc.Node,
		Database: cc.Database,
		Redis:    cc.Redis,
		Payment:  cc.Payment,
		Security: cc.Security,
	}
}

func loadYAMLFile(path string, dst any) error {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return yaml.Unmarshal(b, dst)
}

// LoadCenter loads and validates only Center-relevant configuration
// (defaults < YAML < NETFLOW_* environment variables).
func LoadCenter(path string) (CenterConfig, error) {
	cfg := DefaultCenter()
	if err := loadYAMLFile(path, &cfg); err != nil {
		return cfg, err
	}
	cfg.applyEnv()
	cfg.applyDefaults()
	return cfg, cfg.Validate()
}

// LoadNode loads and validates only Node-relevant configuration
// (defaults < YAML < NETFLOW_* environment variables).
func LoadNode(path string) (NodeConfig, error) {
	cfg := DefaultNode()
	if err := loadYAMLFile(path, &cfg); err != nil {
		return cfg, err
	}
	cfg.applyEnv()
	cfg.applyDefaults()
	return cfg, cfg.Validate()
}

func LoadApp(path string) (App, error) {
	cfg := DefaultApp()
	if err := loadYAMLFile(path, &cfg); err != nil {
		return cfg, err
	}
	cfg.applyEnv()
	cfg.applyDefaults()
	return cfg, cfg.Validate()
}

func setStrEnv(dst *string, keys ...string) {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			*dst = strings.TrimSpace(v)
			return
		}
	}
}

func setIntEnv(dst *int, keys ...string) {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				*dst = n
				return
			}
		}
	}
}

func setBoolEnv(dst *bool, keys ...string) {
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
				*dst = b
				return
			}
		}
	}
}

func (c *CenterConfig) applyEnv() {
	setStrEnv(&c.Center.Addr, "NETFLOW_CENTER_ADDR")
	setStrEnv(&c.Center.AdminToken, "NETFLOW_CENTER_ADMIN_TOKEN", "NETFLOW_ADMIN_TOKEN")
	setStrEnv(&c.Center.AdminUser, "NETFLOW_CENTER_ADMIN_USER", "NETFLOW_ADMIN_USER")
	setStrEnv(&c.Center.AdminPassword, "NETFLOW_CENTER_ADMIN_PASSWORD", "NETFLOW_ADMIN_PASSWORD")
	setIntEnv(&c.Center.PortStart, "NETFLOW_CENTER_PORT_START")
	setIntEnv(&c.Center.PortEnd, "NETFLOW_CENTER_PORT_END")
	setStrEnv(&c.Center.MetricsToken, "NETFLOW_CENTER_METRICS_TOKEN", "NETFLOW_METRICS_TOKEN")

	setStrEnv(&c.Database.DSN, "NETFLOW_DB_DSN", "DATABASE_URL")
	setStrEnv(&c.Database.Host, "NETFLOW_DB_HOST")
	setStrEnv(&c.Database.Port, "NETFLOW_DB_PORT")
	setStrEnv(&c.Database.User, "NETFLOW_DB_USER")
	setStrEnv(&c.Database.Password, "NETFLOW_DB_PASSWORD")
	setStrEnv(&c.Database.Name, "NETFLOW_DB_NAME")
	setStrEnv(&c.Database.SSLMode, "NETFLOW_DB_SSLMODE")
	setStrEnv(&c.Database.ConnectTimeout, "NETFLOW_DB_CONNECT_TIMEOUT")

	setBoolEnv(&c.Redis.Enabled, "NETFLOW_REDIS_ENABLED")
	setStrEnv(&c.Redis.Addr, "NETFLOW_REDIS_ADDR")
	setStrEnv(&c.Redis.Password, "NETFLOW_REDIS_PASSWORD")
	setIntEnv(&c.Redis.DB, "NETFLOW_REDIS_DB")
	setStrEnv(&c.Redis.KeyPrefix, "NETFLOW_REDIS_KEY_PREFIX")
	setIntEnv(&c.Redis.NodeTTLSeconds, "NETFLOW_REDIS_NODE_TTL_SECONDS")
	setIntEnv(&c.Redis.MetricsTTLSeconds, "NETFLOW_REDIS_METRICS_TTL_SECONDS")

	setStrEnv(&c.Payment.WebhookSecret, "NETFLOW_PAYMENT_WEBHOOK_SECRET")
	setStrEnv(&c.Payment.CallbackBaseURL, "NETFLOW_PAYMENT_CALLBACK_BASE_URL")
	setIntEnv(&c.Payment.OrderTTLMinutes, "NETFLOW_PAYMENT_ORDER_TTL_MINUTES")

	setBoolEnv(&c.Security.RejectDefaultSecrets, "NETFLOW_REJECT_DEFAULT_SECRETS")
}

func (c *NodeConfig) applyEnv() {
	setStrEnv(&c.Node.Center, "NETFLOW_NODE_CENTER", "NETFLOW_CENTER")
	setStrEnv(&c.Node.NodeID, "NETFLOW_NODE_ID")
	setStrEnv(&c.Node.NodeAddr, "NETFLOW_NODE_ADDR")
	setStrEnv(&c.Node.PublicDomain, "NETFLOW_NODE_PUBLIC_DOMAIN")
	setStrEnv(&c.Node.Region, "NETFLOW_NODE_REGION")
	setStrEnv(&c.Node.TenantID, "NETFLOW_NODE_TENANT_ID")
	setStrEnv(&c.Node.Transport, "NETFLOW_NODE_TRANSPORT")
	setStrEnv(&c.Node.TunnelListen, "NETFLOW_NODE_TUNNEL_LISTEN")
	setStrEnv(&c.Node.HTTPSListen, "NETFLOW_NODE_HTTPS_LISTEN")
	setStrEnv(&c.Node.HTTPSAddr, "NETFLOW_NODE_HTTPS_ADDR")
	setStrEnv(&c.Node.QUICListen, "NETFLOW_NODE_QUIC_LISTEN")
	setStrEnv(&c.Node.QUICAddr, "NETFLOW_NODE_QUIC_ADDR")
	setStrEnv(&c.Node.TLSCert, "NETFLOW_NODE_TLS_CERT")
	setStrEnv(&c.Node.TLSKey, "NETFLOW_NODE_TLS_KEY")
	setStrEnv(&c.Node.MetricsListen, "NETFLOW_NODE_METRICS_LISTEN")
	setIntEnv(&c.Node.PortStart, "NETFLOW_NODE_PORT_START")
	setIntEnv(&c.Node.PortEnd, "NETFLOW_NODE_PORT_END")
	setStrEnv(&c.Node.Token, "NETFLOW_NODE_TOKEN")

	setBoolEnv(&c.Security.RejectDefaultSecrets, "NETFLOW_REJECT_DEFAULT_SECRETS")
}

func (c *App) applyEnv() {
	cc := CenterConfig{Center: c.Center, Database: c.Database, Redis: c.Redis, Payment: c.Payment, Security: c.Security}
	cc.applyEnv()
	nc := NodeConfig{Node: c.Node, Security: cc.Security}
	nc.applyEnv()
	c.Center, c.Database, c.Redis, c.Payment = cc.Center, cc.Database, cc.Redis, cc.Payment
	c.Node = nc.Node
	c.Security = nc.Security
}

func (c *CenterConfig) applyDefaults() {
	def := DefaultCenter()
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

func (c *NodeConfig) applyDefaults() {
	def := DefaultNode()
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
}

func (c *App) applyDefaults() {
	cc := CenterConfig{Center: c.Center, Database: c.Database, Redis: c.Redis, Payment: c.Payment, Security: c.Security}
	cc.applyDefaults()
	nc := NodeConfig{Node: c.Node, Security: c.Security}
	nc.applyDefaults()
	c.Center, c.Database, c.Redis, c.Payment = cc.Center, cc.Database, cc.Redis, cc.Payment
	c.Node = nc.Node
}

func (c CenterConfig) Validate() error {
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

func (c NodeConfig) Validate() error {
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
	return nil
}

func (c App) Validate() error {
	cc := CenterConfig{Center: c.Center, Database: c.Database, Redis: c.Redis, Payment: c.Payment, Security: c.Security}
	if err := cc.Validate(); err != nil {
		return err
	}
	nc := NodeConfig{Node: c.Node, Security: c.Security}
	return nc.Validate()
}

func (c CenterConfig) ValidateProductionSecrets() error {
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

func (c NodeConfig) ValidateProductionSecrets() error {
	if !c.Security.RejectDefaultSecrets {
		return nil
	}
	if c.Node.Token == "change-me" {
		return errors.New("node.token must be changed when security.reject_default_secrets is true")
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
	return CenterConfig{
		Center: c.Center, Database: c.Database, Redis: c.Redis, Payment: c.Payment, Security: c.Security,
	}.ValidateProductionSecrets()
}

func (c App) ValidateNodeProductionSecrets() error {
	return NodeConfig{Node: c.Node, Security: c.Security}.ValidateProductionSecrets()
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
