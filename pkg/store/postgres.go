package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/acl"
	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/proto"
	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

const (
	RoleAdmin     = "admin"
	RoleCustomer  = "customer"
	DefaultTenant = "default"
)

func NeverExpires() time.Time {
	return time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
}

type Store struct {
	db        *sql.DB
	portStart int
	portEnd   int
}

func OpenDatabase(cfg config.Database, portStart, portEnd int) (*Store, string, error) {
	dsn := cfg.DSN
	if dsn == "" {
		dsn = postgresDSN(cfg)
	}
	s, err := Open(dsn, portStart, portEnd)
	return s, dsn, err
}

func Open(dsn string, portStart, portEnd int) (*Store, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(32)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	s := &Store{db: db, portStart: portStart, portEnd: portEnd}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.db.ExecContext(ctx, rebind(query), args...)
}

func (s *Store) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.db.QueryContext(ctx, rebind(query), args...)
}

func (s *Store) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return s.db.QueryRowContext(ctx, rebind(query), args...)
}

func (s *Store) BeginTx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &Tx{tx: tx, store: s}, nil
}

type Tx struct {
	tx    *sql.Tx
	store *Store
}

func (tx *Tx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tx.tx.ExecContext(ctx, rebind(query), args...)
}

func (tx *Tx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return tx.tx.QueryContext(ctx, rebind(query), args...)
}

func (tx *Tx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return tx.tx.QueryRowContext(ctx, rebind(query), args...)
}

func (tx *Tx) Commit() error   { return tx.tx.Commit() }
func (tx *Tx) Rollback() error { return tx.tx.Rollback() }

func rebind(query string) string {
	var b strings.Builder
	arg := 1
	for _, r := range query {
		if r == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(arg))
			arg++
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func insertIgnore(query, conflict string) string {
	return query + " on conflict " + conflict + " do nothing"
}

func postgresDSN(cfg config.Database) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(cfg.User, cfg.Password),
		Host:   cfg.Host + ":" + cfg.Port,
		Path:   cfg.Name,
	}
	q := u.Query()
	q.Set("sslmode", cfg.SSLMode)
	q.Set("connect_timeout", cfg.ConnectTimeout)
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Store) migrate(ctx context.Context) error {
	stmts := []string{
		`create table if not exists tenants (
			tenant_id text primary key,
			name text not null,
			status text not null default 'active',
			created_at text not null
		)`,
		`create table if not exists users (
			user_id text primary key,
			tenant_id text not null default 'default',
			username text not null unique,
			password_hash text not null,
			role text not null,
			plan_id text not null default '',
			tunnel_limit integer not null,
			monthly_traffic_max bigint not null,
			default_rate_limit bigint not null,
			expires_at text not null,
			created_at text not null,
			disabled_at text not null default ''
		)`,
		`create table if not exists api_tokens (
			token_hash text primary key,
			user_id text not null,
			expires_at text not null,
			created_at text not null,
			revoked_at text not null default '',
			ip text not null default '',
			user_agent text not null default ''
		)`,
		`create table if not exists nodes (
			node_id text primary key,
			addr text not null,
			public_domain text not null default '',
			region_id text not null default 'default',
			tenant_id text not null default '',
			token_hash text not null default '',
			transport text not null default 'tcp',
			transport_addrs text not null default '{}',
			active_connections integer not null default 0,
			port_start integer not null,
			port_end integer not null,
			last_seen_at text not null,
			capabilities text not null default 'tcp,udp',
			disabled_at text not null default ''
		)`,
		`create table if not exists tunnels (
			tunnel_id text primary key,
			tenant_id text not null default 'default',
			user_id text not null,
			client_id text not null,
			node_id text not null,
			region_id text not null default 'default',
			protocol text not null,
			target_addr text not null,
			external_port integer not null,
			tunnel_secret text not null,
			rate_limit_bps bigint not null,
			status text not null,
			rx_bytes bigint not null default 0,
			tx_bytes bigint not null default 0,
			expires_at text not null,
			created_at text not null
		)`,
		`create table if not exists traffic_minutes (
			tunnel_id text not null,
			minute text not null,
			rx_bytes bigint not null,
			tx_bytes bigint not null,
			active_connections integer not null,
			primary key(tunnel_id, minute)
		)`,
		`create table if not exists billing_records (
			record_id text primary key,
			tenant_id text not null default 'default',
			user_id text not null,
			kind text not null,
			amount bigint not null,
			note text not null,
			created_at text not null
		)`,
		`create table if not exists regions (
			region_id text primary key,
			name text not null,
			created_at text not null
		)`,
		`create table if not exists plans (
			plan_id text primary key,
			name text not null,
			days integer not null,
			tunnel_limit integer not null,
			monthly_traffic_max bigint not null,
			default_rate_limit bigint not null,
			price_cents bigint not null default 0,
			currency text not null default 'CNY',
			created_at text not null
		)`,
		`create table if not exists plan_regions (
			plan_id text not null,
			region_id text not null,
			primary key(plan_id, region_id)
		)`,
		`create table if not exists redeem_cards (
			code text primary key,
			plan_id text not null,
			status text not null,
			redeemed_by text not null default '',
			redeemed_at text not null default '',
			expires_at text not null default '',
			created_at text not null
		)`,
		`create table if not exists user_entitlements (
			user_id text primary key,
			plan_id text not null,
			tunnel_limit integer not null,
			monthly_traffic_max bigint not null,
			default_rate_limit bigint not null,
			expires_at text not null,
			updated_at text not null
		)`,
		`create table if not exists acl_rules (
			rule_id text primary key,
			tenant_id text not null default 'default',
			user_id text not null default '',
			tunnel_id text not null default '',
			action text not null,
			cidr text not null default '',
			protocol text not null default 'any',
			target_pattern text not null default '',
			priority integer not null default 100,
			enabled boolean not null default true,
			note text not null default '',
			created_at text not null
		)`,
		`create table if not exists orders (
			order_id text primary key,
			tenant_id text not null default 'default',
			user_id text not null,
			plan_id text not null,
			amount_cents bigint not null,
			currency text not null default 'CNY',
			status text not null,
			provider text not null default 'mock',
			provider_trade_no text not null default '',
			pay_url text not null default '',
			paid_at text not null default '',
			expires_at text not null default '',
			created_at text not null,
			updated_at text not null
		)`,
		`create table if not exists payment_webhook_events (
			event_id text primary key,
			provider text not null,
			order_id text not null,
			event_type text not null,
			created_at text not null
		)`,
		`create table if not exists audit_logs (
			log_id text primary key,
			tenant_id text not null default 'default',
			actor_id text not null default '',
			actor_name text not null default '',
			action text not null,
			target text not null default '',
			ip text not null default '',
			user_agent text not null default '',
			created_at text not null
		)`,
	}
	for _, stmt := range stmts {
		if _, err := s.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		`alter table users add column user_id text not null default ''`,
		`alter table users add column tenant_id text not null default 'default'`,
		`alter table users add column username text not null default ''`,
		`alter table users add column password_hash text not null default ''`,
		`alter table users add column role text not null default 'customer'`,
		`alter table users add column tunnel_limit integer not null default 3`,
		`alter table users add column monthly_traffic_max bigint not null default 0`,
		`alter table users add column default_rate_limit bigint not null default 0`,
		`alter table users add column expires_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table users add column created_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table users add column plan_id text not null default ''`,
		`alter table users add column disabled_at text not null default ''`,
		`alter table api_tokens add column token_hash text not null default ''`,
		`alter table api_tokens add column user_id text not null default ''`,
		`alter table api_tokens add column expires_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table api_tokens add column created_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table api_tokens add column revoked_at text not null default ''`,
		`alter table api_tokens add column ip text not null default ''`,
		`alter table api_tokens add column user_agent text not null default ''`,
		`alter table nodes add column node_id text not null default ''`,
		`alter table nodes add column addr text not null default ''`,
		`alter table nodes add column public_domain text not null default ''`,
		`alter table nodes add column region_id text not null default 'default'`,
		`alter table nodes add column tenant_id text not null default ''`,
		`alter table nodes add column token_hash text not null default ''`,
		`alter table nodes add column transport text not null default 'tcp'`,
		`alter table nodes add column transport_addrs text not null default '{}'`,
		`alter table nodes add column active_connections integer not null default 0`,
		`alter table nodes add column port_start integer not null default 20000`,
		`alter table nodes add column port_end integer not null default 30000`,
		`alter table nodes add column last_seen_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table nodes add column capabilities text not null default 'tcp,udp'`,
		`alter table nodes add column disabled_at text not null default ''`,
		`alter table tunnels add column tunnel_id text not null default ''`,
		`alter table tunnels add column tenant_id text not null default 'default'`,
		`alter table tunnels add column user_id text not null default ''`,
		`alter table tunnels add column client_id text not null default ''`,
		`alter table tunnels add column node_id text not null default ''`,
		`alter table tunnels add column protocol text not null default 'tcp'`,
		`alter table tunnels add column target_addr text not null default ''`,
		`alter table tunnels add column external_port integer not null default 0`,
		`alter table tunnels add column region_id text not null default 'default'`,
		`alter table tunnels add column tunnel_secret text not null default ''`,
		`alter table tunnels add column rate_limit_bps bigint not null default 0`,
		`alter table tunnels add column status text not null default 'active'`,
		`alter table tunnels add column rx_bytes bigint not null default 0`,
		`alter table tunnels add column tx_bytes bigint not null default 0`,
		`alter table tunnels add column expires_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table tunnels add column created_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table redeem_cards add column code text not null default ''`,
		`alter table redeem_cards add column plan_id text not null default ''`,
		`alter table redeem_cards add column status text not null default 'unused'`,
		`alter table redeem_cards add column redeemed_by text not null default ''`,
		`alter table redeem_cards add column redeemed_at text not null default ''`,
		`alter table redeem_cards add column expires_at text not null default ''`,
		`alter table redeem_cards add column created_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table plans add column price_cents bigint not null default 0`,
		`alter table plans add column currency text not null default 'CNY'`,
		`alter table billing_records add column tenant_id text not null default 'default'`,
		`alter table audit_logs add column tenant_id text not null default 'default'`,
	} {
		if _, err := s.ExecContext(ctx, stmt); err != nil && !isDuplicateColumn(err) {
			return err
		}
	}
	// Replace legacy unconditional unique(node_id, external_port) constraint with a
	// partial unique index so closed/suspended tunnels release their ports cleanly.
	_, _ = s.ExecContext(ctx, `alter table tunnels drop constraint if exists tunnels_node_id_external_port_key`)
	if _, err := s.ExecContext(ctx, `create unique index if not exists idx_tunnels_active_node_port on tunnels(node_id, external_port) where status = 'active'`); err != nil {
		return err
	}
	_, _ = s.ExecContext(ctx, `create index if not exists idx_acl_rules_tenant on acl_rules(tenant_id, user_id, tunnel_id)`)
	_, _ = s.ExecContext(ctx, `create index if not exists idx_orders_user on orders(user_id, created_at)`)

	_, _ = s.ExecContext(ctx, `create extension if not exists pgcrypto`)
	s.ensureLegacyIDDefaults(ctx)
	_, _ = s.ExecContext(ctx, `alter table users alter column name set default ''`)
	_, _ = s.ExecContext(ctx, `alter table users alter column password set default ''`)
	for _, stmt := range []string{
		`alter table users alter column monthly_traffic_max type bigint`,
		`alter table users alter column default_rate_limit type bigint`,
		`alter table tunnels alter column rate_limit_bps type bigint`,
		`alter table tunnels alter column rx_bytes type bigint`,
		`alter table tunnels alter column tx_bytes type bigint`,
		`alter table traffic_minutes alter column rx_bytes type bigint`,
		`alter table traffic_minutes alter column tx_bytes type bigint`,
		`alter table billing_records alter column amount type bigint`,
		`alter table plans alter column monthly_traffic_max type bigint`,
		`alter table plans alter column default_rate_limit type bigint`,
		`alter table user_entitlements alter column monthly_traffic_max type bigint`,
		`alter table user_entitlements alter column default_rate_limit type bigint`,
	} {
		if _, err := s.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return s.ensureDefaults(ctx)
}

func (s *Store) ensureLegacyIDDefaults(ctx context.Context) {
	for _, table := range []string{"users", "api_tokens", "nodes", "tunnels", "redeem_cards"} {
		_, _ = s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column id add generated by default as identity`, table))
		_, _ = s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column id set default gen_random_uuid()`, table))
		_, _ = s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column id set default gen_random_uuid()::text`, table))
	}
}

func (s *Store) ensureDefaults(ctx context.Context) error {
	now := encodeTime(time.Now().UTC())
	if _, err := s.ExecContext(ctx, insertIgnore(`insert into tenants(tenant_id, name, status, created_at) values('default', 'Default Tenant', 'active', ?)`, "(tenant_id)"), now); err != nil {
		return err
	}
	if _, err := s.ExecContext(ctx, insertIgnore(`insert into regions(region_id, name, created_at) values('default', 'Default', ?)`, "(region_id)"), now); err != nil {
		return err
	}
	if _, err := s.ExecContext(ctx, insertIgnore(`insert into plans(plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency, created_at) values('trial', 'Trial', 30, 3, 10737418240, 0, 990, 'CNY', ?)`, "(plan_id)"), now); err != nil {
		return err
	}
	_, err := s.ExecContext(ctx, insertIgnore(`insert into plan_regions(plan_id, region_id) values('trial', 'default')`, "(plan_id, region_id)"))
	return err
}

func isDuplicateColumn(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate column") || strings.Contains(msg, "already exists")
}

func normalizeTenant(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return DefaultTenant
	}
	return v
}

func extractHost(addr string) string {
	addr = strings.TrimSpace(addr)
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		return host
	}
	return addr
}

func splitCSV(v string) []string {
	out := []string{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func joinCSV(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return strings.Join(v, ",")
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func (s *Store) ListTenants(ctx context.Context) ([]proto.TenantInfo, error) {
	rows, err := s.QueryContext(ctx, `select tenant_id, name, status, created_at from tenants order by created_at asc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.TenantInfo{}
	for rows.Next() {
		var t proto.TenantInfo
		var created string
		if err := rows.Scan(&t.TenantID, &t.Name, &t.Status, &created); err != nil {
			return nil, err
		}
		t.CreatedAt = parseTime(created)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpsertTenant(ctx context.Context, id, name, status string) (proto.TenantInfo, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return proto.TenantInfo{}, errors.New("tenant_id is required")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = id
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "disabled" {
		return proto.TenantInfo{}, errors.New("tenant status must be active or disabled")
	}
	now := time.Now().UTC()
	_, err := s.ExecContext(ctx, `insert into tenants(tenant_id, name, status, created_at) values(?,?,?,?)
		on conflict(tenant_id) do update set name=excluded.name, status=excluded.status`, id, name, status, encodeTime(now))
	return proto.TenantInfo{TenantID: id, Name: name, Status: status, CreatedAt: now}, err
}

func (s *Store) entitlementForUser(ctx context.Context, userID string) (proto.EntitlementInfo, bool, error) {
	var e proto.EntitlementInfo
	var expires string
	err := s.QueryRowContext(ctx, `select user_id, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at from user_entitlements where user_id = ?`, userID).
		Scan(&e.UserID, &e.PlanID, &e.TunnelLimit, &e.MonthlyTrafficMax, &e.DefaultRateLimit, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, false, nil
	}
	if err != nil {
		return proto.EntitlementInfo{}, false, err
	}
	e.ExpiresAt = parseTime(expires)
	regions, err := s.planRegions(ctx, e.PlanID)
	if err != nil {
		return proto.EntitlementInfo{}, false, err
	}
	e.Regions = regions
	return e, true, nil
}

func (s *Store) planRegions(ctx context.Context, planID string) ([]string, error) {
	rows, err := s.QueryContext(ctx, `select region_id from plan_regions where plan_id = ? order by region_id`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) applyEntitlement(ctx context.Context, u *proto.UserInfo) error {
	e, ok, err := s.entitlementForUser(ctx, u.UserID)
	if err != nil || !ok {
		return err
	}
	u.PlanID = e.PlanID
	u.TunnelLimit = e.TunnelLimit
	u.MonthlyTrafficMax = e.MonthlyTrafficMax
	u.DefaultRateLimit = e.DefaultRateLimit
	u.Regions = e.Regions
	u.ExpiresAt = e.ExpiresAt
	return nil
}

func (s *Store) EnsureAdmin(ctx context.Context, username, password string) error {
	var n int
	if err := s.QueryRowContext(ctx, `select count(*) from users where role = ?`, RoleAdmin).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := s.CreateUser(ctx, username, password, RoleAdmin, 1000, 1<<40, 0, NeverExpires())
	return err
}

func (s *Store) RegisterUser(ctx context.Context, username, password string) (proto.UserInfo, error) {
	u := proto.UserInfo{
		UserID:    newID("usr"),
		TenantID:  DefaultTenant,
		Username:  username,
		Role:      RoleCustomer,
		ExpiresAt: NeverExpires(),
	}
	_, err := s.ExecContext(ctx, `insert into users(user_id, tenant_id, username, password_hash, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, created_at) values(?,?,?,?,?,?,?,?,?,?)`,
		u.UserID, u.TenantID, username, hashPassword(password), u.Role, 0, 0, 0, encodeTime(u.ExpiresAt), encodeTime(time.Now().UTC()))
	return u, err
}

func (s *Store) CreateUser(ctx context.Context, username, password, role string, tunnelLimit int, monthlyTrafficMax, defaultRateLimit int64, expiresAt time.Time) (proto.UserInfo, error) {
	return s.CreateUserWithTenant(ctx, DefaultTenant, username, password, role, tunnelLimit, monthlyTrafficMax, defaultRateLimit, expiresAt)
}

func (s *Store) CreateUserWithTenant(ctx context.Context, tenantID, username, password, role string, tunnelLimit int, monthlyTrafficMax, defaultRateLimit int64, expiresAt time.Time) (proto.UserInfo, error) {
	tenantID = normalizeTenant(tenantID)
	if role == "" {
		role = RoleCustomer
	}
	if tunnelLimit <= 0 {
		tunnelLimit = 3
	}
	if expiresAt.IsZero() {
		expiresAt = NeverExpires()
	}
	_, _ = s.ExecContext(ctx, insertIgnore(`insert into tenants(tenant_id, name, status, created_at) values(?,?,?,?)`, "(tenant_id)"), tenantID, tenantID, "active", encodeTime(time.Now().UTC()))
	u := proto.UserInfo{
		UserID:            newID("usr"),
		TenantID:          tenantID,
		Username:          username,
		Role:              role,
		TunnelLimit:       tunnelLimit,
		MonthlyTrafficMax: monthlyTrafficMax,
		DefaultRateLimit:  defaultRateLimit,
		ExpiresAt:         expiresAt.UTC(),
	}
	_, err := s.ExecContext(ctx, `insert into users(user_id, tenant_id, username, password_hash, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, created_at) values(?,?,?,?,?,?,?,?,?,?)`,
		u.UserID, u.TenantID, username, hashPassword(password), role, u.TunnelLimit, u.MonthlyTrafficMax, u.DefaultRateLimit, encodeTime(u.ExpiresAt), encodeTime(time.Now().UTC()))
	return u, err
}

func (s *Store) Login(ctx context.Context, username, password string) (proto.LoginResponse, error) {
	return s.LoginWithMeta(ctx, username, password, "", "")
}

func (s *Store) LoginWithMeta(ctx context.Context, username, password, ip, userAgent string) (proto.LoginResponse, error) {
	var u proto.UserInfo
	var passHash string
	var expires, disabledAt string
	err := s.QueryRowContext(ctx, `select user_id, tenant_id, username, password_hash, role, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users where username = ?`, username).
		Scan(&u.UserID, &u.TenantID, &u.Username, &passHash, &u.Role, &u.PlanID, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt)
	if err != nil || !checkPassword(passHash, password) {
		return proto.LoginResponse{}, errors.New("invalid username or password")
	}
	if disabledAt != "" {
		return proto.LoginResponse{}, errors.New("account disabled")
	}
	u.TenantID = normalizeTenant(u.TenantID)
	var tenantStatus string
	if err := s.QueryRowContext(ctx, `select status from tenants where tenant_id = ?`, u.TenantID).Scan(&tenantStatus); err == nil && tenantStatus == "disabled" && u.Role != RoleAdmin {
		return proto.LoginResponse{}, errors.New("tenant disabled")
	}
	if !strings.HasPrefix(passHash, "$2") {
		_, _ = s.ExecContext(ctx, `update users set password_hash = ? where user_id = ?`, hashPassword(password), u.UserID)
	}
	u.ExpiresAt = parseTime(expires)
	if err := s.applyEntitlement(ctx, &u); err != nil {
		return proto.LoginResponse{}, err
	}
	token := newToken()
	_, err = s.ExecContext(ctx, `insert into api_tokens(token_hash, user_id, expires_at, created_at, ip, user_agent) values(?,?,?,?,?,?)`, hashSecret(token), u.UserID, encodeTime(time.Now().UTC().AddDate(0, 1, 0)), encodeTime(time.Now().UTC()), ip, userAgent)
	if err != nil {
		return proto.LoginResponse{}, err
	}
	return proto.LoginResponse{Token: token, User: u}, nil
}

func (s *Store) UserByToken(ctx context.Context, token string) (proto.UserInfo, error) {
	var userID string
	var tokenExpires, revokedAt string
	err := s.QueryRowContext(ctx, `select user_id, expires_at, revoked_at from api_tokens where token_hash = ?`, hashSecret(token)).Scan(&userID, &tokenExpires, &revokedAt)
	if err != nil {
		return proto.UserInfo{}, errors.New("unauthorized")
	}
	if revokedAt != "" {
		return proto.UserInfo{}, errors.New("token revoked")
	}
	if time.Now().UTC().After(parseTime(tokenExpires)) {
		return proto.UserInfo{}, errors.New("token expired")
	}
	return s.UserByID(ctx, userID)
}

func (s *Store) UserByID(ctx context.Context, userID string) (proto.UserInfo, error) {
	u, err := s.UserByIDAllowDisabled(ctx, userID)
	if err != nil {
		return u, err
	}
	if !u.DisabledAt.IsZero() {
		return u, errors.New("account disabled")
	}
	return u, nil
}

func (s *Store) UserByIDAllowDisabled(ctx context.Context, userID string) (proto.UserInfo, error) {
	var u proto.UserInfo
	var expires, disabledAt string
	err := s.QueryRowContext(ctx, `select user_id, tenant_id, username, role, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users where user_id = ?`, userID).
		Scan(&u.UserID, &u.TenantID, &u.Username, &u.Role, &u.PlanID, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt)
	u.TenantID = normalizeTenant(u.TenantID)
	u.ExpiresAt = parseTime(expires)
	u.DisabledAt = parseTime(disabledAt)
	if err != nil {
		return u, err
	}
	return u, s.applyEntitlement(ctx, &u)
}

func (s *Store) ListUsers(ctx context.Context) ([]proto.UserInfo, error) {
	rows, err := s.QueryContext(ctx, `select u.user_id, u.tenant_id, u.username, u.role,
		coalesce(nullif(e.plan_id, ''), u.plan_id),
		coalesce(e.tunnel_limit, u.tunnel_limit),
		coalesce(e.monthly_traffic_max, u.monthly_traffic_max),
		coalesce(e.default_rate_limit, u.default_rate_limit),
		coalesce(nullif(e.expires_at, ''), u.expires_at),
		u.disabled_at
		from users u left join user_entitlements e on e.user_id = u.user_id
		order by u.created_at desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.UserInfo{}
	for rows.Next() {
		var u proto.UserInfo
		var expires, disabledAt string
		if err := rows.Scan(&u.UserID, &u.TenantID, &u.Username, &u.Role, &u.PlanID, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt); err != nil {
			return nil, err
		}
		u.TenantID = normalizeTenant(u.TenantID)
		u.ExpiresAt = parseTime(expires)
		u.DisabledAt = parseTime(disabledAt)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UpdateUser(ctx context.Context, userID string, in proto.UpdateUserRequest) (proto.UserInfo, error) {
	u, err := s.UserByIDAllowDisabled(ctx, userID)
	if err != nil {
		return proto.UserInfo{}, err
	}
	username := strings.TrimSpace(in.Username)
	if username == "" {
		username = u.Username
	}
	tenantID := strings.TrimSpace(in.TenantID)
	if tenantID == "" {
		tenantID = normalizeTenant(u.TenantID)
	}
	expiresAt := NeverExpires()
	if strings.TrimSpace(in.ExpiresAt) != "" {
		parsed, err := time.Parse(time.RFC3339, in.ExpiresAt)
		if err != nil {
			return proto.UserInfo{}, errors.New("expires_at must be RFC3339 or empty")
		}
		expiresAt = parsed.UTC()
	}
	disabledAt := ""
	if in.Disabled {
		if !u.DisabledAt.IsZero() {
			disabledAt = encodeTime(u.DisabledAt)
		} else {
			disabledAt = encodeTime(time.Now().UTC())
		}
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.UserInfo{}, err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, insertIgnore(`insert into tenants(tenant_id, name, status, created_at) values(?,?,?,?)`, "(tenant_id)"), tenantID, tenantID, "active", encodeTime(time.Now().UTC()))
	if strings.TrimSpace(in.Password) != "" {
		if _, err := tx.ExecContext(ctx, `update users set tenant_id = ?, username = ?, password_hash = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, disabled_at = ? where user_id = ?`,
			tenantID, username, hashPassword(in.Password), in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, encodeTime(expiresAt), disabledAt, userID); err != nil {
			return proto.UserInfo{}, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `update users set tenant_id = ?, username = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, disabled_at = ? where user_id = ?`,
			tenantID, username, in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, encodeTime(expiresAt), disabledAt, userID); err != nil {
			return proto.UserInfo{}, err
		}
	}
	if in.Disabled {
		_, _ = tx.ExecContext(ctx, `update api_tokens set revoked_at = ? where user_id = ? and revoked_at = ''`, encodeTime(time.Now().UTC()), userID)
		_, _ = tx.ExecContext(ctx, `update tunnels set status = 'closed' where user_id = ? and status = 'active'`, userID)
	}
	_, _ = tx.ExecContext(ctx, `update user_entitlements set tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, updated_at = ? where user_id = ?`,
		in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, encodeTime(expiresAt), encodeTime(time.Now().UTC()), userID)
	if err := tx.Commit(); err != nil {
		return proto.UserInfo{}, err
	}
	return s.UserByIDAllowDisabled(ctx, userID)
}

func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, `update api_tokens set revoked_at = ? where user_id = ? and revoked_at = ''`, encodeTime(time.Now().UTC()), userID)
	_, _ = tx.ExecContext(ctx, `update tunnels set status = 'closed' where user_id = ? and status <> 'closed'`, userID)
	_, _ = tx.ExecContext(ctx, `delete from user_entitlements where user_id = ?`, userID)
	_, _ = tx.ExecContext(ctx, `delete from acl_rules where user_id = ?`, userID)
	res, err := tx.ExecContext(ctx, `delete from users where user_id = ? and role <> ?`, userID, RoleAdmin)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("user not found or cannot delete admin")
	}
	return tx.Commit()
}

func (s *Store) UpsertNode(ctx context.Context, in proto.RegisterNodeRequest) error {
	_, err := s.UpsertNodeWithChange(ctx, in)
	return err
}

// UpsertNodeWithChange records node registration/heartbeat and avoids redundant
// metadata/region/tenant writes when only heartbeat timestamp or connection
// counts changed. It returns changed=true on initial registration or metadata change.
func (s *Store) UpsertNodeWithChange(ctx context.Context, in proto.RegisterNodeRequest) (bool, error) {
	start, end := in.PortStart, in.PortEnd
	if start == 0 {
		start, end = s.portStart, s.portEnd
	}
	regionID := in.RegionID
	if regionID == "" {
		regionID = "default"
	}
	tr := strings.ToLower(strings.TrimSpace(in.Transport))
	if tr == "" {
		tr = "tcp"
	}
	addrs := map[string]string{}
	for k, v := range in.TransportAddrs {
		if strings.TrimSpace(v) != "" {
			addrs[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	if _, ok := addrs[tr]; !ok && in.Addr != "" {
		addrs[tr] = in.Addr
	}
	addrsJSON, _ := json.Marshal(addrs)
	caps := in.Capabilities
	if len(caps) == 0 {
		caps = []string{"tcp", "udp"}
	}
	capsCSV := joinCSV(caps)
	tenantID := strings.TrimSpace(in.TenantID)
	tokenHash := hashSecret(in.Token)
	now := encodeTime(time.Now().UTC())

	// Fast path for steady-state heartbeats when node metadata is unchanged.
	var exAddr, exPub, exRegion, exTenant, exTokenHash, exTr, exAddrs, exCaps string
	var exStart, exEnd int
	err := s.QueryRowContext(ctx, `select addr, public_domain, region_id, tenant_id, token_hash, transport, transport_addrs, port_start, port_end, capabilities from nodes where node_id = ?`, in.NodeID).
		Scan(&exAddr, &exPub, &exRegion, &exTenant, &exTokenHash, &exTr, &exAddrs, &exStart, &exEnd, &exCaps)
	if err == nil &&
		exAddr == in.Addr &&
		exPub == in.PublicDomain &&
		exRegion == regionID &&
		exTenant == tenantID &&
		exTokenHash == tokenHash &&
		exTr == tr &&
		exAddrs == string(addrsJSON) &&
		exStart == start &&
		exEnd == end &&
		exCaps == capsCSV {
		_, err = s.ExecContext(ctx, `update nodes set last_seen_at = ?, active_connections = ? where node_id = ?`, now, in.ActiveConnections, in.NodeID)
		return false, err
	}

	if tenantID != "" {
		_, _ = s.ExecContext(ctx, insertIgnore(`insert into tenants(tenant_id, name, status, created_at) values(?,?,?,?)`, "(tenant_id)"), tenantID, tenantID, "active", now)
	}
	_, err = s.ExecContext(ctx, insertIgnore(`insert into regions(region_id, name, created_at) values(?,?,?)`, "(region_id)"), regionID, regionID, now)
	if err != nil {
		return false, err
	}
	_, err = s.ExecContext(ctx, `insert into nodes(node_id, addr, public_domain, region_id, tenant_id, token_hash, transport, transport_addrs, active_connections, port_start, port_end, last_seen_at, capabilities)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?)
		on conflict(node_id) do update set
			addr=excluded.addr,
			public_domain=excluded.public_domain,
			region_id=excluded.region_id,
			tenant_id=excluded.tenant_id,
			token_hash=excluded.token_hash,
			transport=excluded.transport,
			transport_addrs=excluded.transport_addrs,
			active_connections=excluded.active_connections,
			port_start=excluded.port_start,
			port_end=excluded.port_end,
			last_seen_at=excluded.last_seen_at,
			capabilities=excluded.capabilities`,
		in.NodeID, in.Addr, in.PublicDomain, regionID, tenantID, tokenHash, tr, string(addrsJSON), in.ActiveConnections, start, end, now, capsCSV)
	return true, err
}

func (s *Store) NodeTokenValid(ctx context.Context, nodeID, token string) bool {
	var tokenHash, disabledAt string
	err := s.QueryRowContext(ctx, `select token_hash, disabled_at from nodes where node_id = ?`, nodeID).Scan(&tokenHash, &disabledAt)
	if err != nil || disabledAt != "" {
		return false
	}
	return tokenHash != "" && tokenHash == hashSecret(token)
}

func (s *Store) ListNodes(ctx context.Context) ([]proto.NodeInfo, error) {
	return s.listNodes(ctx, nil, nil)
}

func (s *Store) ListNodesForUser(ctx context.Context, user *proto.UserInfo) ([]proto.NodeInfo, error) {
	return s.listNodes(ctx, user, nil)
}

func (s *Store) ListNodesForUserWithCache(ctx context.Context, user *proto.UserInfo, nodeCache cache.NodeCache) ([]proto.NodeInfo, error) {
	return s.listNodes(ctx, user, nodeCache)
}

func (s *Store) listNodes(ctx context.Context, user *proto.UserInfo, nodeCache cache.NodeCache) ([]proto.NodeInfo, error) {
	q := `select node_id, addr, public_domain, region_id, tenant_id, transport, transport_addrs, active_connections, port_start, port_end, last_seen_at, capabilities, disabled_at from nodes`
	var args []any
	isCustomer := user != nil && user.Role != RoleAdmin
	if isCustomer {
		if len(user.Regions) == 0 {
			return []proto.NodeInfo{}, nil
		}
		q += ` where disabled_at = '' and (tenant_id = '' or tenant_id = ?) and region_id in (` + strings.TrimRight(strings.Repeat("?,", len(user.Regions)), ",") + `)`
		args = append(args, normalizeTenant(user.TenantID))
		for _, r := range user.Regions {
			args = append(args, r)
		}
	}
	q += ` order by node_id`
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	raw := []proto.NodeInfo{}
	ids := []string{}
	for rows.Next() {
		var n proto.NodeInfo
		var seen, caps, addrsRaw, disabledAt string
		if err := rows.Scan(&n.NodeID, &n.Addr, &n.PublicDomain, &n.RegionID, &n.TenantID, &n.Transport, &addrsRaw, &n.ActiveConnections, &n.PortStart, &n.PortEnd, &seen, &caps, &disabledAt); err != nil {
			return nil, err
		}
		n.LastSeenAt = parseTime(seen)
		n.DisabledAt = parseTime(disabledAt)
		n.Capabilities = splitCSV(caps)
		if len(n.Capabilities) == 0 {
			n.Capabilities = []string{"tcp", "udp"}
		}
		if n.Transport == "" {
			n.Transport = "tcp"
		}
		if addrsRaw != "" {
			_ = json.Unmarshal([]byte(addrsRaw), &n.TransportAddrs)
		}
		if len(n.TransportAddrs) == 0 && n.Addr != "" {
			n.TransportAddrs = map[string]string{n.Transport: n.Addr}
		}
		n.PublicHost = extractHost(n.Addr)
		if n.PublicDomain != "" {
			n.PublicHost = n.PublicDomain
		}
		n.OnlineSource = "postgres"
		n.Status = "offline"
		if time.Since(n.LastSeenAt) <= 30*time.Second {
			n.Status = "online"
		}
		if disabledAt != "" {
			n.Status = "disabled"
		}
		raw = append(raw, n)
		ids = append(ids, n.NodeID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var cached map[string]cache.NodeHeartbeat
	if nodeCache != nil && len(ids) > 0 {
		cached, _ = nodeCache.GetNodeHeartbeats(ctx, ids)
	}
	out := make([]proto.NodeInfo, 0, len(raw))
	for _, n := range raw {
		if hb, ok := cached[n.NodeID]; ok && n.Status != "disabled" {
			if hb.LastSeenAt.After(n.LastSeenAt) {
				n.LastSeenAt = hb.LastSeenAt
			}
			n.ActiveConnections = hb.ActiveConnections
			if len(hb.TransportAddrs) > 0 {
				n.TransportAddrs = hb.TransportAddrs
			}
			n.Status = "online"
			if nodeCache.Enabled() {
				n.OnlineSource = "redis"
			} else {
				n.OnlineSource = "memory"
			}
		}
		if isCustomer && n.Status != "online" {
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Store) CreateTunnel(ctx context.Context, user proto.UserInfo, in proto.CreateTunnelRequest) (proto.TunnelInfo, error) {
	return s.CreateTunnelWithCache(ctx, user, in, nil)
}

func (s *Store) CreateTunnelWithCache(ctx context.Context, user proto.UserInfo, in proto.CreateTunnelRequest, nodeCache cache.NodeCache) (proto.TunnelInfo, error) {
	tenantID := normalizeTenant(user.TenantID)
	if user.Role != RoleAdmin && user.PlanID == "" {
		return proto.TunnelInfo{}, errors.New("no active plan; redeem a card or purchase a plan first")
	}
	if time.Now().UTC().After(user.ExpiresAt) {
		return proto.TunnelInfo{}, errors.New("account expired")
	}
	if user.MonthlyTrafficMax > 0 {
		var used int64
		if err := s.QueryRowContext(ctx, `select coalesce(sum(rx_bytes + tx_bytes), 0) from tunnels where user_id = ?`, user.UserID).Scan(&used); err != nil {
			return proto.TunnelInfo{}, err
		}
		if used >= user.MonthlyTrafficMax {
			return proto.TunnelInfo{}, errors.New("monthly traffic quota exceeded")
		}
	}
	var active int
	if err := s.QueryRowContext(ctx, `select count(*) from tunnels where user_id = ? and status = 'active'`, user.UserID).Scan(&active); err != nil {
		return proto.TunnelInfo{}, err
	}
	if user.TunnelLimit > 0 && active >= user.TunnelLimit {
		return proto.TunnelInfo{}, errors.New("tunnel quota exceeded")
	}
	var node proto.NodeInfo
	var seen, disabledAt string
	err := s.QueryRowContext(ctx, `select node_id, addr, public_domain, region_id, tenant_id, port_start, port_end, last_seen_at, disabled_at from nodes where node_id = ?`, in.NodeID).
		Scan(&node.NodeID, &node.Addr, &node.PublicDomain, &node.RegionID, &node.TenantID, &node.PortStart, &node.PortEnd, &seen, &disabledAt)
	if err != nil {
		return proto.TunnelInfo{}, errors.New("node not found")
	}
	if disabledAt != "" {
		return proto.TunnelInfo{}, errors.New("node disabled")
	}
	nodeOnline := time.Since(parseTime(seen)) <= 30*time.Second
	if !nodeOnline && nodeCache != nil {
		if hbs, err := nodeCache.GetNodeHeartbeats(ctx, []string{node.NodeID}); err == nil {
			if _, ok := hbs[node.NodeID]; ok {
				nodeOnline = true
			}
		}
	}
	if !nodeOnline {
		return proto.TunnelInfo{}, errors.New("node offline")
	}
	if user.Role != RoleAdmin && node.TenantID != "" && node.TenantID != tenantID {
		return proto.TunnelInfo{}, errors.New("node belongs to another tenant")
	}
	if user.Role != RoleAdmin && len(user.Regions) > 0 && !contains(user.Regions, node.RegionID) {
		return proto.TunnelInfo{}, errors.New("node region is not available for current plan")
	}

	// Enforce tenant/user target ACL rules before creating the tunnel.
	if rules, err := s.EffectiveACLRulesForUser(ctx, tenantID, user.UserID); err == nil && len(rules) > 0 {
		if err := acl.EvaluateTarget(rules, in.TargetAddr, in.Protocol); err != nil {
			return proto.TunnelInfo{}, err
		}
	}

	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.TunnelInfo{}, err
	}
	defer tx.Rollback()
	// Serialize port allocation per node within PostgreSQL to avoid races.
	_, _ = tx.ExecContext(ctx, `select pg_advisory_xact_lock(hashtext(?))`, node.NodeID)

	port := in.ExternalPort
	if port == 0 {
		port, err = allocatePortTx(ctx, tx, node.NodeID, node.PortStart, node.PortEnd)
		if err != nil {
			return proto.TunnelInfo{}, err
		}
	} else {
		var used int
		if err := tx.QueryRowContext(ctx, `select count(*) from tunnels where node_id = ? and external_port = ? and status = 'active'`, node.NodeID, port).Scan(&used); err != nil {
			return proto.TunnelInfo{}, err
		}
		if used > 0 {
			return proto.TunnelInfo{}, errors.New("external_port already allocated on this node")
		}
	}
	if port < node.PortStart || port > node.PortEnd {
		return proto.TunnelInfo{}, errors.New("external_port outside node range")
	}

	publicHost := extractHost(node.Addr)
	if node.PublicDomain != "" {
		publicHost = node.PublicDomain
	}
	t := proto.TunnelInfo{
		TunnelID:     newID("tun"),
		TenantID:     tenantID,
		UserID:       user.UserID,
		ClientID:     in.ClientID,
		NodeID:       in.NodeID,
		RegionID:     node.RegionID,
		Protocol:     strings.ToLower(in.Protocol),
		TargetAddr:   in.TargetAddr,
		ExternalPort: port,
		PublicHost:   publicHost,
		TunnelSecret: newToken(),
		RateLimitBPS: user.DefaultRateLimit,
		Status:       "active",
		ExpiresAt:    user.ExpiresAt,
		CreatedAt:    time.Now().UTC(),
	}
	if _, err := tx.ExecContext(ctx, `insert into tunnels(tunnel_id, tenant_id, user_id, client_id, node_id, region_id, protocol, target_addr, external_port, tunnel_secret, rate_limit_bps, status, expires_at, created_at) values(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.TunnelID, t.TenantID, t.UserID, t.ClientID, t.NodeID, t.RegionID, t.Protocol, t.TargetAddr, t.ExternalPort, t.TunnelSecret, t.RateLimitBPS, t.Status, encodeTime(t.ExpiresAt), encodeTime(t.CreatedAt)); err != nil {
		return proto.TunnelInfo{}, err
	}
	if err := tx.Commit(); err != nil {
		return proto.TunnelInfo{}, err
	}
	return t, nil
}

func allocatePortTx(ctx context.Context, tx *Tx, nodeID string, start, end int) (int, error) {
	rows, err := tx.QueryContext(ctx, `select external_port from tunnels where node_id = ? and status = 'active' and external_port between ? and ?`, nodeID, start, end)
	if err != nil {
		return 0, err
	}
	used := map[int]struct{}{}
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return 0, err
		}
		used[p] = struct{}{}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for p := start; p <= end; p++ {
		if _, ok := used[p]; !ok {
			return p, nil
		}
	}
	return 0, errors.New("no available external_port on node")
}

func (s *Store) ListTunnels(ctx context.Context, user *proto.UserInfo, nodeID string) ([]proto.TunnelInfo, error) {
	q := `select t.tunnel_id, t.tenant_id, t.user_id, t.client_id, t.node_id, t.region_id, t.protocol, t.target_addr, t.external_port,
		n.public_domain, n.addr, t.tunnel_secret, t.rate_limit_bps, t.status, t.rx_bytes, t.tx_bytes, t.expires_at, t.created_at
		from tunnels t join nodes n on n.node_id = t.node_id where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and t.user_id = ? and t.tenant_id = ?`
		args = append(args, user.UserID, normalizeTenant(user.TenantID))
	}
	if nodeID != "" {
		q += ` and t.node_id = ? and t.status = 'active' and n.disabled_at = ''`
		args = append(args, nodeID)
	}
	q += ` order by t.created_at desc`
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []proto.TunnelInfo{}
	for rows.Next() {
		var t proto.TunnelInfo
		var pubDomain, nodeAddr, exp, created string
		if err := rows.Scan(&t.TunnelID, &t.TenantID, &t.UserID, &t.ClientID, &t.NodeID, &t.RegionID, &t.Protocol, &t.TargetAddr, &t.ExternalPort, &pubDomain, &nodeAddr, &t.TunnelSecret, &t.RateLimitBPS, &t.Status, &t.RxBytes, &t.TxBytes, &exp, &created); err != nil {
			rows.Close()
			return nil, err
		}
		t.TenantID = normalizeTenant(t.TenantID)
		t.PublicHost = extractHost(nodeAddr)
		if pubDomain != "" {
			t.PublicHost = pubDomain
		}
		t.ExpiresAt = parseTime(exp)
		t.CreatedAt = parseTime(created)
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// When node fetches active assignments, batch-load all effective ACL rules
	// in a single query to avoid N+1 database round-trips.
	if nodeID != "" && len(out) > 0 {
		s.attachACLRulesBatch(ctx, out)
	}
	return out, nil
}

func (s *Store) attachACLRulesBatch(ctx context.Context, tunnels []proto.TunnelInfo) {
	tenantSet := make(map[string]struct{}, len(tunnels))
	tenants := make([]any, 0, len(tunnels))
	for _, t := range tunnels {
		tid := normalizeTenant(t.TenantID)
		if _, ok := tenantSet[tid]; !ok {
			tenantSet[tid] = struct{}{}
			tenants = append(tenants, tid)
		}
	}
	q := `select rule_id, tenant_id, user_id, tunnel_id, action, cidr, protocol, target_pattern, priority, enabled, note, created_at
		from acl_rules
		where enabled = true and tenant_id in (` + strings.TrimRight(strings.Repeat("?,", len(tenants)), ",") + `)
		order by priority asc`
	allRules, err := s.scanACLRules(ctx, q, tenants...)
	if err != nil || len(allRules) == 0 {
		return
	}
	byTenant := make(map[string][]proto.ACLRuleInfo, len(tenantSet))
	for _, r := range allRules {
		tid := normalizeTenant(r.TenantID)
		byTenant[tid] = append(byTenant[tid], r)
	}
	for i := range tunnels {
		t := &tunnels[i]
		candidates := byTenant[normalizeTenant(t.TenantID)]
		if len(candidates) == 0 {
			continue
		}
		matched := make([]proto.ACLRuleInfo, 0, len(candidates))
		for _, r := range candidates {
			if (r.UserID == "" || r.UserID == t.UserID) && (r.TunnelID == "" || r.TunnelID == t.TunnelID) {
				matched = append(matched, r)
			}
		}
		t.ACLRules = matched
	}
}

func (s *Store) AddTraffic(ctx context.Context, reports []proto.TrafficReport) error {
	if len(reports) == 0 {
		return nil
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seenTunnels := make(map[string]struct{}, len(reports))
	tunnelArgs := make([]any, 0, len(reports))
	for _, r := range reports {
		minute := r.Minute.UTC().Truncate(time.Minute)
		if minute.IsZero() {
			minute = time.Now().UTC().Truncate(time.Minute)
		}
		if _, err := tx.ExecContext(ctx, `insert into traffic_minutes(tunnel_id, minute, rx_bytes, tx_bytes, active_connections) values(?,?,?,?,?)
			on conflict(tunnel_id, minute) do update set rx_bytes=traffic_minutes.rx_bytes+excluded.rx_bytes, tx_bytes=traffic_minutes.tx_bytes+excluded.tx_bytes, active_connections=excluded.active_connections`,
			r.TunnelID, encodeTime(minute), r.RxBytes, r.TxBytes, r.ActiveConnections); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `update tunnels set rx_bytes = rx_bytes + ?, tx_bytes = tx_bytes + ? where tunnel_id = ?`, r.RxBytes, r.TxBytes, r.TunnelID); err != nil {
			return err
		}
		if _, ok := seenTunnels[r.TunnelID]; !ok {
			seenTunnels[r.TunnelID] = struct{}{}
			tunnelArgs = append(tunnelArgs, r.TunnelID)
		}
	}
	// Run quota check once per batch, scoped only to users whose tunnels reported traffic.
	placeholders := strings.TrimRight(strings.Repeat("?,", len(tunnelArgs)), ",")
	if _, err := tx.ExecContext(ctx, `update tunnels set status = 'suspended' where status = 'active' and user_id in (
		select distinct t0.user_id from tunnels t0
		join user_entitlements e on e.user_id = t0.user_id
		where t0.tunnel_id in (`+placeholders+`) and e.monthly_traffic_max > 0 and
		(select coalesce(sum(rx_bytes + tx_bytes), 0) from tunnels tt where tt.user_id = t0.user_id) >= e.monthly_traffic_max
	)`, tunnelArgs...); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListRegions(ctx context.Context) ([]proto.RegionInfo, error) {
	rows, err := s.QueryContext(ctx, `select region_id, name from regions order by region_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.RegionInfo{}
	for rows.Next() {
		var r proto.RegionInfo
		if err := rows.Scan(&r.RegionID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertRegion(ctx context.Context, id, name string) (proto.RegionInfo, error) {
	if id == "" {
		return proto.RegionInfo{}, errors.New("region_id is required")
	}
	if name == "" {
		name = id
	}
	_, err := s.ExecContext(ctx, `insert into regions(region_id, name, created_at) values(?,?,?)
		on conflict(region_id) do update set name=excluded.name`, id, name, encodeTime(time.Now().UTC()))
	return proto.RegionInfo{RegionID: id, Name: name}, err
}

func (s *Store) ListPlans(ctx context.Context) ([]proto.PlanInfo, error) {
	rows, err := s.QueryContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency from plans order by created_at desc`)
	if err != nil {
		return nil, err
	}
	out := []proto.PlanInfo{}
	for rows.Next() {
		var p proto.PlanInfo
		if err := rows.Scan(&p.PlanID, &p.Name, &p.Days, &p.TunnelLimit, &p.MonthlyTrafficMax, &p.DefaultRateLimit, &p.PriceCents, &p.Currency); err != nil {
			rows.Close()
			return nil, err
		}
		if p.Currency == "" {
			p.Currency = "CNY"
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Batch-load all plan_regions in one query instead of N+1 per plan.
	regRows, err := s.QueryContext(ctx, `select plan_id, region_id from plan_regions order by region_id`)
	if err != nil {
		return nil, err
	}
	defer regRows.Close()
	regMap := map[string][]string{}
	for regRows.Next() {
		var pid, rid string
		if err := regRows.Scan(&pid, &rid); err != nil {
			return nil, err
		}
		regMap[pid] = append(regMap[pid], rid)
	}
	if err := regRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if list := regMap[out[i].PlanID]; list != nil {
			out[i].Regions = list
		} else {
			out[i].Regions = []string{}
		}
	}
	return out, nil
}

func (s *Store) UpsertPlan(ctx context.Context, p proto.PlanInfo) (proto.PlanInfo, error) {
	if p.PlanID == "" {
		p.PlanID = newID("plan")
	}
	if p.Name == "" {
		return proto.PlanInfo{}, errors.New("plan name is required")
	}
	if p.Days <= 0 {
		p.Days = 30
	}
	if p.Currency == "" {
		p.Currency = "CNY"
	}
	if p.PriceCents < 0 {
		return proto.PlanInfo{}, errors.New("price_cents must be >= 0")
	}
	if len(p.Regions) == 0 {
		p.Regions = []string{"default"}
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.PlanInfo{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `insert into plans(plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency, created_at) values(?,?,?,?,?,?,?,?,?)
		on conflict(plan_id) do update set name=excluded.name, days=excluded.days, tunnel_limit=excluded.tunnel_limit, monthly_traffic_max=excluded.monthly_traffic_max, default_rate_limit=excluded.default_rate_limit, price_cents=excluded.price_cents, currency=excluded.currency`,
		p.PlanID, p.Name, p.Days, p.TunnelLimit, p.MonthlyTrafficMax, p.DefaultRateLimit, p.PriceCents, p.Currency, encodeTime(time.Now().UTC())); err != nil {
		return proto.PlanInfo{}, err
	}
	if _, err := tx.ExecContext(ctx, `delete from plan_regions where plan_id = ?`, p.PlanID); err != nil {
		return proto.PlanInfo{}, err
	}
	for _, region := range p.Regions {
		if _, err := tx.ExecContext(ctx, insertIgnore(`insert into regions(region_id, name, created_at) values(?,?,?)`, "(region_id)"), region, region, encodeTime(time.Now().UTC())); err != nil {
			return proto.PlanInfo{}, err
		}
		if _, err := tx.ExecContext(ctx, `insert into plan_regions(plan_id, region_id) values(?,?)`, p.PlanID, region); err != nil {
			return proto.PlanInfo{}, err
		}
	}
	return p, tx.Commit()
}

func (s *Store) GenerateCards(ctx context.Context, planID string, count int) ([]proto.RedeemCardInfo, error) {
	if count <= 0 || count > 1000 {
		return nil, errors.New("count must be between 1 and 1000")
	}
	var exists int
	if err := s.QueryRowContext(ctx, `select count(*) from plans where plan_id = ?`, planID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, errors.New("plan not found")
	}
	out := make([]proto.RedeemCardInfo, 0, count)
	for i := 0; i < count; i++ {
		c := proto.RedeemCardInfo{Code: strings.ToUpper(newToken()[:20]), PlanID: planID, Status: "unused", CreatedAt: time.Now().UTC()}
		if _, err := s.ExecContext(ctx, `insert into redeem_cards(code, plan_id, status, created_at) values(?,?,?,?)`, c.Code, c.PlanID, c.Status, encodeTime(c.CreatedAt)); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Store) ListCards(ctx context.Context) ([]proto.RedeemCardInfo, error) {
	rows, err := s.QueryContext(ctx, `select code, plan_id, status, redeemed_by, redeemed_at, expires_at, created_at from redeem_cards order by created_at desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.RedeemCardInfo{}
	for rows.Next() {
		var c proto.RedeemCardInfo
		var redeemedAt, expiresAt, createdAt string
		if err := rows.Scan(&c.Code, &c.PlanID, &c.Status, &c.RedeemedBy, &redeemedAt, &expiresAt, &createdAt); err != nil {
			return nil, err
		}
		c.RedeemedAt = parseTime(redeemedAt)
		c.ExpiresAt = parseTime(expiresAt)
		c.CreatedAt = parseTime(createdAt)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CloseTunnel(ctx context.Context, tunnelID string) error {
	res, err := s.ExecContext(ctx, `update tunnels set status = 'closed' where tunnel_id = ? and status <> 'closed'`, tunnelID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("tunnel not found or already closed")
	}
	return nil
}

func (s *Store) CloseTunnelForUser(ctx context.Context, user proto.UserInfo, tunnelID string) error {
	if user.Role == RoleAdmin {
		return s.CloseTunnel(ctx, tunnelID)
	}
	res, err := s.ExecContext(ctx, `update tunnels set status = 'closed' where tunnel_id = ? and user_id = ? and tenant_id = ? and status <> 'closed'`,
		tunnelID, user.UserID, normalizeTenant(user.TenantID))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("tunnel not found or already closed")
	}
	return nil
}

func (s *Store) DisableUser(ctx context.Context, userID string) error {
	res, err := s.ExecContext(ctx, `update users set disabled_at = ? where user_id = ? and disabled_at = ''`, encodeTime(time.Now().UTC()), userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("user not found or already disabled")
	}
	_, _ = s.ExecContext(ctx, `update api_tokens set revoked_at = ? where user_id = ? and revoked_at = ''`, encodeTime(time.Now().UTC()), userID)
	_, _ = s.ExecContext(ctx, `update tunnels set status = 'closed' where user_id = ? and status = 'active'`, userID)
	return nil
}

func (s *Store) DisableNode(ctx context.Context, nodeID string) error {
	res, err := s.ExecContext(ctx, `update nodes set disabled_at = ? where node_id = ? and disabled_at = ''`, encodeTime(time.Now().UTC()), nodeID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("node not found or already disabled")
	}
	_, _ = s.ExecContext(ctx, `update tunnels set status = 'closed' where node_id = ? and status = 'active'`, nodeID)
	return nil
}

// ACL CRUD & Evaluation Lookups

func (s *Store) CreateACLRule(ctx context.Context, actor proto.UserInfo, in proto.ACLRuleInfo) (proto.ACLRuleInfo, error) {
	if err := in.Validate(); err != nil {
		return proto.ACLRuleInfo{}, err
	}
	rule := proto.ACLRuleInfo{
		RuleID:        newID("acl"),
		TenantID:      normalizeTenant(in.TenantID),
		UserID:        strings.TrimSpace(in.UserID),
		TunnelID:      strings.TrimSpace(in.TunnelID),
		Action:        strings.ToLower(strings.TrimSpace(in.Action)),
		CIDR:          strings.TrimSpace(in.CIDR),
		Protocol:      strings.ToLower(strings.TrimSpace(in.Protocol)),
		TargetPattern: strings.TrimSpace(in.TargetPattern),
		Priority:      in.Priority,
		Enabled:       in.Enabled,
		Note:          strings.TrimSpace(in.Note),
		CreatedAt:     time.Now().UTC(),
	}
	if rule.Protocol == "" {
		rule.Protocol = "any"
	}
	if rule.Priority == 0 {
		rule.Priority = 100
	}
	if actor.Role != RoleAdmin {
		rule.TenantID = normalizeTenant(actor.TenantID)
		rule.UserID = actor.UserID
		if rule.TunnelID != "" {
			var owner string
			err := s.QueryRowContext(ctx, `select user_id from tunnels where tunnel_id = ? and tenant_id = ?`, rule.TunnelID, rule.TenantID).Scan(&owner)
			if err != nil || owner != actor.UserID {
				return proto.ACLRuleInfo{}, errors.New("tunnel not found in your tenant")
			}
		}
	}
	_, err := s.ExecContext(ctx, `insert into acl_rules(rule_id, tenant_id, user_id, tunnel_id, action, cidr, protocol, target_pattern, priority, enabled, note, created_at) values(?,?,?,?,?,?,?,?,?,?,?,?)`,
		rule.RuleID, rule.TenantID, rule.UserID, rule.TunnelID, rule.Action, rule.CIDR, rule.Protocol, rule.TargetPattern, rule.Priority, rule.Enabled, rule.Note, encodeTime(rule.CreatedAt))
	return rule, err
}

func (s *Store) ListACLRules(ctx context.Context, user *proto.UserInfo, tunnelID string) ([]proto.ACLRuleInfo, error) {
	q := `select rule_id, tenant_id, user_id, tunnel_id, action, cidr, protocol, target_pattern, priority, enabled, note, created_at from acl_rules where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and tenant_id = ? and (user_id = '' or user_id = ?)`
		args = append(args, normalizeTenant(user.TenantID), user.UserID)
	}
	if tunnelID != "" {
		q += ` and tunnel_id = ?`
		args = append(args, tunnelID)
	}
	q += ` order by priority asc, created_at desc`
	return s.scanACLRules(ctx, q, args...)
}

func (s *Store) EffectiveACLRulesForUser(ctx context.Context, tenantID, userID string) ([]proto.ACLRuleInfo, error) {
	q := `select rule_id, tenant_id, user_id, tunnel_id, action, cidr, protocol, target_pattern, priority, enabled, note, created_at
		from acl_rules
		where enabled = true and tenant_id = ? and (user_id = '' or user_id = ?) and tunnel_id = ''
		order by priority asc`
	return s.scanACLRules(ctx, q, normalizeTenant(tenantID), userID)
}

func (s *Store) EffectiveACLRulesForTunnel(ctx context.Context, t proto.TunnelInfo) ([]proto.ACLRuleInfo, error) {
	q := `select rule_id, tenant_id, user_id, tunnel_id, action, cidr, protocol, target_pattern, priority, enabled, note, created_at
		from acl_rules
		where enabled = true and tenant_id = ? and (user_id = '' or user_id = ?) and (tunnel_id = '' or tunnel_id = ?)
		order by priority asc`
	return s.scanACLRules(ctx, q, normalizeTenant(t.TenantID), t.UserID, t.TunnelID)
}

func (s *Store) scanACLRules(ctx context.Context, query string, args ...any) ([]proto.ACLRuleInfo, error) {
	rows, err := s.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.ACLRuleInfo{}
	for rows.Next() {
		var r proto.ACLRuleInfo
		var created string
		if err := rows.Scan(&r.RuleID, &r.TenantID, &r.UserID, &r.TunnelID, &r.Action, &r.CIDR, &r.Protocol, &r.TargetPattern, &r.Priority, &r.Enabled, &r.Note, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = parseTime(created)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteACLRule(ctx context.Context, actor proto.UserInfo, ruleID string) error {
	var res sql.Result
	var err error
	if actor.Role == RoleAdmin {
		res, err = s.ExecContext(ctx, `delete from acl_rules where rule_id = ?`, ruleID)
	} else {
		res, err = s.ExecContext(ctx, `delete from acl_rules where rule_id = ? and user_id = ? and tenant_id = ?`, ruleID, actor.UserID, normalizeTenant(actor.TenantID))
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("acl rule not found")
	}
	return nil
}

// Orders, Payment Webhooks & Billing

func (s *Store) CreateOrder(ctx context.Context, user proto.UserInfo, req proto.CreateOrderRequest, callbackBaseURL string, ttlMinutes int) (proto.OrderInfo, error) {
	if err := req.Validate(); err != nil {
		return proto.OrderInfo{}, err
	}
	var plan proto.PlanInfo
	err := s.QueryRowContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency from plans where plan_id = ?`, req.PlanID).
		Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit, &plan.PriceCents, &plan.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.OrderInfo{}, errors.New("plan not found")
	}
	if err != nil {
		return proto.OrderInfo{}, err
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = "mock"
	}
	if plan.Currency == "" {
		plan.Currency = "CNY"
	}
	if ttlMinutes <= 0 {
		ttlMinutes = 30
	}
	now := time.Now().UTC()
	orderID := newID("ord")
	base := strings.TrimRight(strings.TrimSpace(callbackBaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:18000"
	}
	ord := proto.OrderInfo{
		OrderID:     orderID,
		TenantID:    normalizeTenant(user.TenantID),
		UserID:      user.UserID,
		PlanID:      plan.PlanID,
		AmountCents: plan.PriceCents,
		Currency:    plan.Currency,
		Status:      "pending",
		Provider:    provider,
		PayURL:      fmt.Sprintf("%s/pay/%s?provider=%s", base, orderID, provider),
		ExpiresAt:   now.Add(time.Duration(ttlMinutes) * time.Minute),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_, err = s.ExecContext(ctx, `insert into orders(order_id, tenant_id, user_id, plan_id, amount_cents, currency, status, provider, pay_url, expires_at, created_at, updated_at) values(?,?,?,?,?,?,?,?,?,?,?,?)`,
		ord.OrderID, ord.TenantID, ord.UserID, ord.PlanID, ord.AmountCents, ord.Currency, ord.Status, ord.Provider, ord.PayURL, encodeTime(ord.ExpiresAt), encodeTime(ord.CreatedAt), encodeTime(ord.UpdatedAt))
	return ord, err
}

func (s *Store) ListOrders(ctx context.Context, user *proto.UserInfo) ([]proto.OrderInfo, error) {
	q := `select order_id, tenant_id, user_id, plan_id, amount_cents, currency, status, provider, provider_trade_no, pay_url, paid_at, expires_at, created_at, updated_at from orders where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and user_id = ? and tenant_id = ?`
		args = append(args, user.UserID, normalizeTenant(user.TenantID))
	}
	q += ` order by created_at desc`
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.OrderInfo{}
	for rows.Next() {
		var o proto.OrderInfo
		var paidAt, expAt, createdAt, updatedAt string
		if err := rows.Scan(&o.OrderID, &o.TenantID, &o.UserID, &o.PlanID, &o.AmountCents, &o.Currency, &o.Status, &o.Provider, &o.ProviderTradeNo, &o.PayURL, &paidAt, &expAt, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		o.PaidAt = parseTime(paidAt)
		o.ExpiresAt = parseTime(expAt)
		o.CreatedAt = parseTime(createdAt)
		o.UpdatedAt = parseTime(updatedAt)
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) CancelOrder(ctx context.Context, actor proto.UserInfo, orderID string) error {
	now := encodeTime(time.Now().UTC())
	var res sql.Result
	var err error
	if actor.Role == RoleAdmin {
		res, err = s.ExecContext(ctx, `update orders set status = 'canceled', updated_at = ? where order_id = ? and status = 'pending'`, now, orderID)
	} else {
		res, err = s.ExecContext(ctx, `update orders set status = 'canceled', updated_at = ? where order_id = ? and user_id = ? and tenant_id = ? and status = 'pending'`, now, orderID, actor.UserID, normalizeTenant(actor.TenantID))
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("pending order not found")
	}
	return nil
}

// ApplyPaymentWebhook processes a signed payment provider webhook idempotently,
// fulfilling the user's plan entitlement and recording billing entries inside a
// single transaction.
func (s *Store) ApplyPaymentWebhook(ctx context.Context, provider string, evt proto.PaymentWebhookEvent) (proto.OrderInfo, bool, error) {
	if strings.TrimSpace(evt.OrderID) == "" || strings.TrimSpace(evt.EventType) == "" {
		return proto.OrderInfo{}, false, errors.New("order_id and event_type are required")
	}
	if evt.EventID == "" {
		evt.EventID = fmt.Sprintf("%s:%s:%s", provider, evt.OrderID, evt.EventType)
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.OrderInfo{}, false, err
	}
	defer tx.Rollback()

	var seen int
	if err := tx.QueryRowContext(ctx, `select count(*) from payment_webhook_events where event_id = ?`, evt.EventID).Scan(&seen); err != nil {
		return proto.OrderInfo{}, false, err
	}

	var ord proto.OrderInfo
	var paidAt, expAt, createdAt, updatedAt string
	err = tx.QueryRowContext(ctx, `select order_id, tenant_id, user_id, plan_id, amount_cents, currency, status, provider, provider_trade_no, pay_url, paid_at, expires_at, created_at, updated_at from orders where order_id = ? for update`, evt.OrderID).
		Scan(&ord.OrderID, &ord.TenantID, &ord.UserID, &ord.PlanID, &ord.AmountCents, &ord.Currency, &ord.Status, &ord.Provider, &ord.ProviderTradeNo, &ord.PayURL, &paidAt, &expAt, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.OrderInfo{}, false, errors.New("order not found")
	}
	if err != nil {
		return proto.OrderInfo{}, false, err
	}
	ord.PaidAt = parseTime(paidAt)
	ord.ExpiresAt = parseTime(expAt)
	ord.CreatedAt = parseTime(createdAt)
	ord.UpdatedAt = parseTime(updatedAt)

	if seen > 0 {
		return ord, true, nil
	}

	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(evt.EventType)) {
	case "payment.succeeded":
		if ord.Status == "paid" {
			_, _ = tx.ExecContext(ctx, insertIgnore(`insert into payment_webhook_events(event_id, provider, order_id, event_type, created_at) values(?,?,?,?,?)`, "(event_id)"), evt.EventID, provider, ord.OrderID, evt.EventType, encodeTime(now))
			return ord, true, tx.Commit()
		}
		if ord.Status != "pending" {
			return proto.OrderInfo{}, false, fmt.Errorf("cannot pay order in status %s", ord.Status)
		}
		if evt.AmountCents > 0 && evt.AmountCents != ord.AmountCents {
			return proto.OrderInfo{}, false, errors.New("payment amount mismatch")
		}
		var plan proto.PlanInfo
		if err := tx.QueryRowContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit from plans where plan_id = ?`, ord.PlanID).
			Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit); err != nil {
			return proto.OrderInfo{}, false, errors.New("order plan not found")
		}
		if _, err := grantPlanEntitlementTx(ctx, tx, ord.UserID, plan); err != nil {
			return proto.OrderInfo{}, false, err
		}
		paidTime := evt.PaidAt.UTC()
		if paidTime.IsZero() {
			paidTime = now
		}
		ord.Status = "paid"
		ord.ProviderTradeNo = evt.ProviderTradeNo
		ord.PaidAt = paidTime
		ord.UpdatedAt = now
		if _, err := tx.ExecContext(ctx, `update orders set status = ?, provider_trade_no = ?, paid_at = ?, updated_at = ? where order_id = ?`,
			ord.Status, ord.ProviderTradeNo, encodeTime(ord.PaidAt), encodeTime(ord.UpdatedAt), ord.OrderID); err != nil {
			return proto.OrderInfo{}, false, err
		}
		if _, err := tx.ExecContext(ctx, `insert into billing_records(record_id, tenant_id, user_id, kind, amount, note, created_at) values(?,?,?,?,?,?,?)`,
			newID("bill"), ord.TenantID, ord.UserID, "order_paid", ord.AmountCents, fmt.Sprintf("order=%s plan=%s provider=%s", ord.OrderID, ord.PlanID, provider), encodeTime(now)); err != nil {
			return proto.OrderInfo{}, false, err
		}
	case "payment.failed":
		if ord.Status == "pending" {
			ord.Status = "failed"
			ord.UpdatedAt = now
			if _, err := tx.ExecContext(ctx, `update orders set status = ?, updated_at = ? where order_id = ?`, ord.Status, encodeTime(now), ord.OrderID); err != nil {
				return proto.OrderInfo{}, false, err
			}
		}
	case "payment.refunded":
		if ord.Status == "paid" {
			ord.Status = "refunded"
			ord.UpdatedAt = now
			if _, err := tx.ExecContext(ctx, `update orders set status = ?, updated_at = ? where order_id = ?`, ord.Status, encodeTime(now), ord.OrderID); err != nil {
				return proto.OrderInfo{}, false, err
			}
			if _, err := tx.ExecContext(ctx, `insert into billing_records(record_id, tenant_id, user_id, kind, amount, note, created_at) values(?,?,?,?,?,?,?)`,
				newID("bill"), ord.TenantID, ord.UserID, "order_refunded", -ord.AmountCents, fmt.Sprintf("refund order=%s provider=%s", ord.OrderID, provider), encodeTime(now)); err != nil {
				return proto.OrderInfo{}, false, err
			}
		}
	default:
		return proto.OrderInfo{}, false, fmt.Errorf("unsupported webhook event_type %q", evt.EventType)
	}
	if _, err := tx.ExecContext(ctx, insertIgnore(`insert into payment_webhook_events(event_id, provider, order_id, event_type, created_at) values(?,?,?,?,?)`, "(event_id)"), evt.EventID, provider, ord.OrderID, evt.EventType, encodeTime(now)); err != nil {
		return proto.OrderInfo{}, false, err
	}
	return ord, false, tx.Commit()
}

func (s *Store) ListBillingRecords(ctx context.Context, user *proto.UserInfo) ([]proto.BillingRecordInfo, error) {
	q := `select record_id, tenant_id, user_id, kind, amount, note, created_at from billing_records where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and user_id = ? and tenant_id = ?`
		args = append(args, user.UserID, normalizeTenant(user.TenantID))
	}
	q += ` order by created_at desc limit 200`
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.BillingRecordInfo{}
	for rows.Next() {
		var b proto.BillingRecordInfo
		var created string
		if err := rows.Scan(&b.RecordID, &b.TenantID, &b.UserID, &b.Kind, &b.Amount, &b.Note, &created); err != nil {
			return nil, err
		}
		b.CreatedAt = parseTime(created)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) MetricsSummary(ctx context.Context, nodeCache cache.NodeCache) (proto.MetricsSummary, error) {
	var sum proto.MetricsSummary
	nodes, err := s.ListNodesForUserWithCache(ctx, nil, nodeCache)
	if err != nil {
		return sum, err
	}
	var shortMetrics map[string]cache.ShortTermMetrics
	if nodeCache != nil {
		sum.RedisEnabled = nodeCache.Enabled()
		sum.RedisHealthy = nodeCache.Healthy(ctx)
		if list, err := nodeCache.ListShortTermMetrics(ctx); err == nil {
			shortMetrics = make(map[string]cache.ShortTermMetrics, len(list))
			for _, item := range list {
				shortMetrics[item.NodeID] = item
			}
		}
	}
	sum.RealtimeNodes = make([]proto.NodeRealtimeMetric, 0, len(nodes))
	for _, n := range nodes {
		switch n.Status {
		case "online":
			sum.NodesOnline++
		case "disabled":
			sum.NodesDisabled++
		default:
			sum.NodesOffline++
		}
		rt := proto.NodeRealtimeMetric{
			NodeID:            n.NodeID,
			RegionID:          n.RegionID,
			Status:            n.Status,
			OnlineSource:      n.OnlineSource,
			ActiveConnections: n.ActiveConnections,
			LastSeenAt:        n.LastSeenAt,
		}
		if sm, ok := shortMetrics[n.NodeID]; ok {
			rt.RxBytes = sm.RxBytes
			rt.TxBytes = sm.TxBytes
			if sm.ActiveConnections > rt.ActiveConnections {
				rt.ActiveConnections = sm.ActiveConnections
			}
		}
		sum.RealtimeNodes = append(sum.RealtimeNodes, rt)
	}
	_ = s.QueryRowContext(ctx, `select
		coalesce(sum(case when status='active' then 1 else 0 end), 0),
		coalesce(sum(case when status='closed' then 1 else 0 end), 0),
		coalesce(sum(case when status='suspended' then 1 else 0 end), 0),
		coalesce(sum(rx_bytes), 0),
		coalesce(sum(tx_bytes), 0)
		from tunnels`).Scan(&sum.TunnelsActive, &sum.TunnelsClosed, &sum.TunnelsSuspended, &sum.TotalRxBytes, &sum.TotalTxBytes)
	_ = s.QueryRowContext(ctx, `select
		coalesce(sum(case when status='pending' then 1 else 0 end), 0),
		coalesce(sum(case when status='paid' then 1 else 0 end), 0),
		coalesce(sum(case when status='paid' then amount_cents else 0 end), 0)
		from orders`).Scan(&sum.OrdersPending, &sum.OrdersPaid, &sum.RevenueCents)
	_ = s.QueryRowContext(ctx, `select count(*) from acl_rules where enabled = true`).Scan(&sum.ACLRulesCount)
	_ = s.QueryRowContext(ctx, `select count(*) from tenants`).Scan(&sum.TenantsCount)
	return sum, nil
}

func (s *Store) RevokeToken(ctx context.Context, token string) error {
	res, err := s.ExecContext(ctx, `update api_tokens set revoked_at = ? where token_hash = ? and revoked_at = ''`, encodeTime(time.Now().UTC()), hashSecret(token))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("session not found or already revoked")
	}
	return nil
}

func (s *Store) ListSessions(ctx context.Context, userID string) ([]proto.SessionInfo, error) {
	rows, err := s.QueryContext(ctx, `select token_hash, expires_at, created_at, revoked_at, ip, user_agent from api_tokens where user_id = ? order by created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.SessionInfo{}
	for rows.Next() {
		var sess proto.SessionInfo
		var expiresAt, createdAt, revokedAt string
		if err := rows.Scan(&sess.TokenHash, &expiresAt, &createdAt, &revokedAt, &sess.IP, &sess.UserAgent); err != nil {
			return nil, err
		}
		if len(sess.TokenHash) > 12 {
			sess.TokenHash = sess.TokenHash[:12]
		}
		sess.ExpiresAt = parseTime(expiresAt)
		sess.CreatedAt = parseTime(createdAt)
		sess.RevokedAt = parseTime(revokedAt)
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) AddAuditLog(ctx context.Context, in proto.AuditLogInfo) error {
	if in.LogID == "" {
		in.LogID = newID("log")
	}
	if in.TenantID == "" {
		in.TenantID = DefaultTenant
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = time.Now().UTC()
	}
	_, err := s.ExecContext(ctx, `insert into audit_logs(log_id, tenant_id, actor_id, actor_name, action, target, ip, user_agent, created_at) values(?,?,?,?,?,?,?,?,?)`,
		in.LogID, in.TenantID, in.ActorID, in.ActorName, in.Action, in.Target, in.IP, in.UserAgent, encodeTime(in.CreatedAt))
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]proto.AuditLogInfo, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.QueryContext(ctx, `select log_id, tenant_id, actor_id, actor_name, action, target, ip, user_agent, created_at from audit_logs order by created_at desc limit ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.AuditLogInfo{}
	for rows.Next() {
		var log proto.AuditLogInfo
		var createdAt string
		if err := rows.Scan(&log.LogID, &log.TenantID, &log.ActorID, &log.ActorName, &log.Action, &log.Target, &log.IP, &log.UserAgent, &createdAt); err != nil {
			return nil, err
		}
		log.CreatedAt = parseTime(createdAt)
		out = append(out, log)
	}
	return out, rows.Err()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// SweepExpired transitions overdue pending orders to expired, closes active
// tunnels past their expires_at timestamp, and prunes old expired/revoked tokens.
func (s *Store) SweepExpired(ctx context.Context) (expiredOrders, expiredTunnels, prunedTokens int64, err error) {
	now := time.Now().UTC()
	nowStr := encodeTime(now)
	if res, e := s.ExecContext(ctx, `update orders set status = 'expired', updated_at = ? where status = 'pending' and expires_at <> '' and expires_at < ?`, nowStr, nowStr); e == nil {
		expiredOrders, _ = res.RowsAffected()
	} else {
		return 0, 0, 0, e
	}
	if res, e := s.ExecContext(ctx, `update tunnels set status = 'expired' where status = 'active' and expires_at <> '' and expires_at < ?`, nowStr); e == nil {
		expiredTunnels, _ = res.RowsAffected()
	} else {
		return expiredOrders, 0, 0, e
	}
	pruneCutoff := encodeTime(now.AddDate(0, 0, -7))
	if res, e := s.ExecContext(ctx, `delete from api_tokens where (revoked_at <> '' and revoked_at < ?) or expires_at < ?`, pruneCutoff, pruneCutoff); e == nil {
		prunedTokens, _ = res.RowsAffected()
	} else {
		return expiredOrders, expiredTunnels, 0, e
	}
	return expiredOrders, expiredTunnels, prunedTokens, nil
}

func (s *Store) RedeemCard(ctx context.Context, user proto.UserInfo, code string) (proto.EntitlementInfo, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	defer tx.Rollback()
	var plan proto.PlanInfo
	err = tx.QueryRowContext(ctx, `select p.plan_id, p.name, p.days, p.tunnel_limit, p.monthly_traffic_max, p.default_rate_limit
		from redeem_cards c join plans p on p.plan_id = c.plan_id where c.code = ? and c.status = 'unused' for update of c`, code).
		Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, errors.New("card not found or already redeemed")
	}
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	e, err := grantPlanEntitlementTx(ctx, tx, user.UserID, plan)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	e.TenantID = normalizeTenant(user.TenantID)
	if _, err := tx.ExecContext(ctx, `update redeem_cards set status = 'redeemed', redeemed_by = ?, redeemed_at = ?, expires_at = ? where code = ?`, user.UserID, encodeTime(time.Now().UTC()), encodeTime(e.ExpiresAt), code); err != nil {
		return proto.EntitlementInfo{}, err
	}
	_, _ = tx.ExecContext(ctx, `insert into billing_records(record_id, tenant_id, user_id, kind, amount, note, created_at) values(?,?,?,?,?,?,?)`,
		newID("bill"), e.TenantID, user.UserID, "card_redeemed", 0, fmt.Sprintf("card=%s plan=%s", code, plan.PlanID), encodeTime(time.Now().UTC()))
	return e, tx.Commit()
}

func grantPlanEntitlementTx(ctx context.Context, tx *Tx, userID string, plan proto.PlanInfo) (proto.EntitlementInfo, error) {
	regionRows, err := tx.QueryContext(ctx, `select region_id from plan_regions where plan_id = ? order by region_id`, plan.PlanID)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	var regions []string
	for regionRows.Next() {
		var region string
		if err := regionRows.Scan(&region); err != nil {
			regionRows.Close()
			return proto.EntitlementInfo{}, err
		}
		regions = append(regions, region)
	}
	if err := regionRows.Close(); err != nil {
		return proto.EntitlementInfo{}, err
	}
	start := time.Now().UTC()
	var currentExpires string
	err = tx.QueryRowContext(ctx, `select expires_at from user_entitlements where user_id = ?`, userID).Scan(&currentExpires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, err
	}
	if current := parseTime(currentExpires); current.After(start) {
		start = current
	}
	expiresAt := start.AddDate(0, 0, plan.Days)
	e := proto.EntitlementInfo{UserID: userID, PlanID: plan.PlanID, TunnelLimit: plan.TunnelLimit, MonthlyTrafficMax: plan.MonthlyTrafficMax, DefaultRateLimit: plan.DefaultRateLimit, Regions: regions, ExpiresAt: expiresAt}
	if _, err := tx.ExecContext(ctx, `insert into user_entitlements(user_id, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, updated_at) values(?,?,?,?,?,?,?)
		on conflict(user_id) do update set plan_id=excluded.plan_id, tunnel_limit=excluded.tunnel_limit, monthly_traffic_max=excluded.monthly_traffic_max, default_rate_limit=excluded.default_rate_limit, expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		e.UserID, e.PlanID, e.TunnelLimit, e.MonthlyTrafficMax, e.DefaultRateLimit, encodeTime(e.ExpiresAt), encodeTime(time.Now().UTC())); err != nil {
		return proto.EntitlementInfo{}, err
	}
	if _, err := tx.ExecContext(ctx, `update users set plan_id = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ? where user_id = ?`,
		e.PlanID, e.TunnelLimit, e.MonthlyTrafficMax, e.DefaultRateLimit, encodeTime(e.ExpiresAt), e.UserID); err != nil {
		return proto.EntitlementInfo{}, err
	}
	return e, nil
}

func hashSecret(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func hashPassword(v string) string {
	out, err := bcrypt.GenerateFromPassword([]byte(v), bcrypt.DefaultCost)
	if err != nil {
		return hashSecret(v)
	}
	return string(out)
}

func checkPassword(hash, plain string) bool {
	if strings.HasPrefix(hash, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
	}
	return hash == hashSecret(plain)
}

func newToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
		return hex.EncodeToString(sum[:])
	}
	return hex.EncodeToString(b)
}

func newID(prefix string) string    { return fmt.Sprintf("%s_%s", prefix, newToken()[:16]) }
func encodeTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func parseTime(v string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, v)
	return t
}
