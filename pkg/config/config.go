package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

type App struct {
	Center   Center   `yaml:"center"`
	Node     Node     `yaml:"node"`
	Database Database `yaml:"database"`
	Security Security `yaml:"security"`
}

type Center struct {
	Addr          string `yaml:"addr"`
	AdminToken    string `yaml:"admin_token"`
	AdminUser     string `yaml:"admin_user"`
	AdminPassword string `yaml:"admin_password"`
	PortStart     int    `yaml:"port_start"`
	PortEnd       int    `yaml:"port_end"`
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

type Node struct {
	Center       string `yaml:"center"`
	NodeID       string `yaml:"node_id"`
	NodeAddr     string `yaml:"node_addr"`
	PublicDomain string `yaml:"public_domain"`
	Region       string `yaml:"region"`
	TunnelListen string `yaml:"tunnel_listen"`
	PortStart    int    `yaml:"port_start"`
	PortEnd      int    `yaml:"port_end"`
	Token        string `yaml:"token"`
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
	}
}

func LoadApp(path string) (App, error) {
	cfg := DefaultApp()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return cfg, err
	}
	cfg.applyDefaults()
	return cfg, cfg.Validate()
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
	if _, _, err := net.SplitHostPort(c.Node.NodeAddr); err != nil {
		return fmt.Errorf("node.node_addr must be host:port: %w", err)
	}
	if _, _, err := net.SplitHostPort(c.Node.TunnelListen); err != nil {
		return fmt.Errorf("node.tunnel_listen must be host:port or :port: %w", err)
	}
	if err := validatePortRange("node", c.Node.PortStart, c.Node.PortEnd); err != nil {
		return err
	}
	if c.Node.Token == "" {
		return errors.New("node.token is required")
	}
	return nil
}

func (c App) ValidateProductionSecrets() error {
	if !c.Security.RejectDefaultSecrets {
		return nil
	}
	if c.Center.AdminToken == "change-me" {
		return errors.New("center.admin_token must be changed when security.reject_default_secrets is true")
	}
	if c.Center.AdminUser == "admin" && c.Center.AdminPassword == "admin" {
		return errors.New("center.admin_password must be changed when security.reject_default_secrets is true")
	}
	if c.Node.Token == "change-me" {
		return errors.New("node.token must be changed when security.reject_default_secrets is true")
	}
	if c.Database.Password == "housevhub" && c.Database.DSN == "" {
		return errors.New("database.password must be changed when security.reject_default_secrets is true")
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
