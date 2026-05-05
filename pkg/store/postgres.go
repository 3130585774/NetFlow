package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/proto"
	_ "github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

const (
	RoleAdmin    = "admin"
	RoleCustomer = "customer"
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
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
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
		`create table if not exists users (
			user_id text primary key,
			username text not null unique,
			password_hash text not null,
			role text not null,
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
			token_hash text not null default '',
			port_start integer not null,
			port_end integer not null,
			last_seen_at text not null,
			capabilities text not null default 'tcp',
			disabled_at text not null default ''
		)`,
		`create table if not exists tunnels (
			tunnel_id text primary key,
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
			created_at text not null,
			unique(node_id, external_port)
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
		`create table if not exists audit_logs (
			log_id text primary key,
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
		`alter table nodes add column token_hash text not null default ''`,
		`alter table nodes add column port_start integer not null default 20000`,
		`alter table nodes add column port_end integer not null default 30000`,
		`alter table nodes add column last_seen_at text not null default '1970-01-01T00:00:00Z'`,
		`alter table nodes add column capabilities text not null default 'tcp'`,
		`alter table nodes add column disabled_at text not null default ''`,
		`alter table tunnels add column tunnel_id text not null default ''`,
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
	} {
		if _, err := s.ExecContext(ctx, stmt); err != nil && !isDuplicateColumn(err) {
			return err
		}
	}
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
	if _, err := s.ExecContext(ctx, insertIgnore(`insert into regions(region_id, name, created_at) values('default', 'Default', ?)`, "(region_id)"), now); err != nil {
		return err
	}
	if _, err := s.ExecContext(ctx, insertIgnore(`insert into plans(plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, created_at) values('trial', 'Trial', 30, 3, 10737418240, 0, ?)`, "(plan_id)"), now); err != nil {
		return err
	}
	_, err := s.ExecContext(ctx, insertIgnore(`insert into plan_regions(plan_id, region_id) values('trial', 'default')`, "(plan_id, region_id)"))
	return err
}

func isDuplicateColumn(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate column") || strings.Contains(msg, "already exists")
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
		Username:  username,
		Role:      RoleCustomer,
		ExpiresAt: NeverExpires(),
	}
	_, err := s.ExecContext(ctx, `insert into users(user_id, username, password_hash, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, created_at) values(?,?,?,?,?,?,?,?,?)`,
		u.UserID, username, hashPassword(password), u.Role, 0, 0, 0, encodeTime(u.ExpiresAt), encodeTime(time.Now().UTC()))
	return u, err
}

func (s *Store) CreateUser(ctx context.Context, username, password, role string, tunnelLimit int, monthlyTrafficMax, defaultRateLimit int64, expiresAt time.Time) (proto.UserInfo, error) {
	if role == "" {
		role = RoleCustomer
	}
	if tunnelLimit <= 0 {
		tunnelLimit = 3
	}
	if expiresAt.IsZero() {
		expiresAt = NeverExpires()
	}
	u := proto.UserInfo{
		UserID:            newID("usr"),
		Username:          username,
		Role:              role,
		TunnelLimit:       tunnelLimit,
		MonthlyTrafficMax: monthlyTrafficMax,
		DefaultRateLimit:  defaultRateLimit,
		ExpiresAt:         expiresAt.UTC(),
	}
	_, err := s.ExecContext(ctx, `insert into users(user_id, username, password_hash, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, created_at) values(?,?,?,?,?,?,?,?,?)`,
		u.UserID, username, hashPassword(password), role, u.TunnelLimit, u.MonthlyTrafficMax, u.DefaultRateLimit, encodeTime(u.ExpiresAt), encodeTime(time.Now().UTC()))
	return u, err
}

func (s *Store) Login(ctx context.Context, username, password string) (proto.LoginResponse, error) {
	return s.LoginWithMeta(ctx, username, password, "", "")
}

func (s *Store) LoginWithMeta(ctx context.Context, username, password, ip, userAgent string) (proto.LoginResponse, error) {
	var u proto.UserInfo
	var passHash string
	var expires, disabledAt string
	err := s.QueryRowContext(ctx, `select user_id, username, password_hash, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users where username = ?`, username).
		Scan(&u.UserID, &u.Username, &passHash, &u.Role, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt)
	if err != nil || !checkPassword(passHash, password) {
		return proto.LoginResponse{}, errors.New("invalid username or password")
	}
	if disabledAt != "" {
		return proto.LoginResponse{}, errors.New("account disabled")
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
	err := s.QueryRowContext(ctx, `select user_id, username, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users where user_id = ?`, userID).
		Scan(&u.UserID, &u.Username, &u.Role, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt)
	u.ExpiresAt = parseTime(expires)
	u.DisabledAt = parseTime(disabledAt)
	if err != nil {
		return u, err
	}
	return u, s.applyEntitlement(ctx, &u)
}

func (s *Store) ListUsers(ctx context.Context) ([]proto.UserInfo, error) {
	rows, err := s.QueryContext(ctx, `select user_id, username, role, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users order by created_at desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.UserInfo{}
	for rows.Next() {
		var u proto.UserInfo
		var expires, disabledAt string
		if err := rows.Scan(&u.UserID, &u.Username, &u.Role, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt); err != nil {
			return nil, err
		}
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
	if strings.TrimSpace(in.Password) != "" {
		if _, err := tx.ExecContext(ctx, `update users set username = ?, password_hash = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, disabled_at = ? where user_id = ?`,
			username, hashPassword(in.Password), in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, encodeTime(expiresAt), disabledAt, userID); err != nil {
			return proto.UserInfo{}, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `update users set username = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, disabled_at = ? where user_id = ?`,
			username, in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, encodeTime(expiresAt), disabledAt, userID); err != nil {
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
	start, end := in.PortStart, in.PortEnd
	if start == 0 {
		start, end = s.portStart, s.portEnd
	}
	regionID := in.RegionID
	if regionID == "" {
		regionID = "default"
	}
	_, err := s.ExecContext(ctx, insertIgnore(`insert into regions(region_id, name, created_at) values(?,?,?)`, "(region_id)"), regionID, regionID, encodeTime(time.Now().UTC()))
	if err != nil {
		return err
	}
	_, err = s.ExecContext(ctx, `insert into nodes(node_id, addr, public_domain, region_id, token_hash, port_start, port_end, last_seen_at, capabilities) values(?,?,?,?,?,?,?,?,?)
		on conflict(node_id) do update set addr=excluded.addr, public_domain=excluded.public_domain, region_id=excluded.region_id, token_hash=excluded.token_hash, port_start=excluded.port_start, port_end=excluded.port_end, last_seen_at=excluded.last_seen_at`,
		in.NodeID, in.Addr, in.PublicDomain, regionID, hashSecret(in.Token), start, end, encodeTime(time.Now().UTC()), "tcp,udp")
	return err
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
	return s.listNodes(ctx, nil)
}

func (s *Store) ListNodesForUser(ctx context.Context, user *proto.UserInfo) ([]proto.NodeInfo, error) {
	return s.listNodes(ctx, user)
}

func (s *Store) listNodes(ctx context.Context, user *proto.UserInfo) ([]proto.NodeInfo, error) {
	q := `select node_id, addr, public_domain, region_id, port_start, port_end, last_seen_at, disabled_at from nodes`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		if len(user.Regions) == 0 {
			return []proto.NodeInfo{}, nil
		}
		q += ` where disabled_at = '' and last_seen_at >= ? and region_id in (` + strings.TrimRight(strings.Repeat("?,", len(user.Regions)), ",") + `)`
		args = append(args, encodeTime(time.Now().UTC().Add(-30*time.Second)))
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
	out := []proto.NodeInfo{}
	for rows.Next() {
		var n proto.NodeInfo
		var seen, disabledAt string
		if err := rows.Scan(&n.NodeID, &n.Addr, &n.PublicDomain, &n.RegionID, &n.PortStart, &n.PortEnd, &seen, &disabledAt); err != nil {
			return nil, err
		}
		n.LastSeenAt = parseTime(seen)
		n.DisabledAt = parseTime(disabledAt)
		n.Capabilities = []string{"tcp", "udp"}
		n.PublicHost = n.Addr
		n.Status = "offline"
		if time.Since(n.LastSeenAt) <= 30*time.Second {
			n.Status = "online"
		}
		if disabledAt != "" {
			n.Status = "disabled"
		}
		if n.PublicDomain != "" {
			n.PublicHost = n.PublicDomain
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) CreateTunnel(ctx context.Context, user proto.UserInfo, in proto.CreateTunnelRequest) (proto.TunnelInfo, error) {
	if user.Role != RoleAdmin && user.PlanID == "" {
		return proto.TunnelInfo{}, errors.New("no active plan; redeem a card first")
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
	err := s.QueryRowContext(ctx, `select node_id, addr, public_domain, region_id, port_start, port_end, last_seen_at, disabled_at from nodes where node_id = ?`, in.NodeID).
		Scan(&node.NodeID, &node.Addr, &node.PublicDomain, &node.RegionID, &node.PortStart, &node.PortEnd, &seen, &disabledAt)
	if err != nil {
		return proto.TunnelInfo{}, errors.New("node not found")
	}
	if disabledAt != "" {
		return proto.TunnelInfo{}, errors.New("node disabled")
	}
	if time.Since(parseTime(seen)) > 30*time.Second {
		return proto.TunnelInfo{}, errors.New("node offline")
	}
	if user.Role != RoleAdmin && len(user.Regions) > 0 && !contains(user.Regions, node.RegionID) {
		return proto.TunnelInfo{}, errors.New("node region is not available for current plan")
	}
	port := in.ExternalPort
	if port == 0 {
		var err error
		port, err = s.allocatePort(ctx, node.NodeID, node.PortStart, node.PortEnd)
		if err != nil {
			return proto.TunnelInfo{}, err
		}
	}
	if port < node.PortStart || port > node.PortEnd {
		return proto.TunnelInfo{}, errors.New("external_port outside node range")
	}
	t := proto.TunnelInfo{
		TunnelID:     newID("tun"),
		UserID:       user.UserID,
		ClientID:     in.ClientID,
		NodeID:       in.NodeID,
		RegionID:     node.RegionID,
		Protocol:     in.Protocol,
		TargetAddr:   in.TargetAddr,
		ExternalPort: port,
		PublicHost:   node.Addr,
		TunnelSecret: newToken(),
		RateLimitBPS: user.DefaultRateLimit,
		Status:       "active",
		ExpiresAt:    user.ExpiresAt,
		CreatedAt:    time.Now().UTC(),
	}
	if node.PublicDomain != "" {
		t.PublicHost = node.PublicDomain
	}
	_, err = s.ExecContext(ctx, `insert into tunnels(tunnel_id, user_id, client_id, node_id, region_id, protocol, target_addr, external_port, tunnel_secret, rate_limit_bps, status, expires_at, created_at) values(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.TunnelID, t.UserID, t.ClientID, t.NodeID, t.RegionID, t.Protocol, t.TargetAddr, t.ExternalPort, t.TunnelSecret, t.RateLimitBPS, t.Status, encodeTime(t.ExpiresAt), encodeTime(t.CreatedAt))
	return t, err
}

func (s *Store) allocatePort(ctx context.Context, nodeID string, start, end int) (int, error) {
	for p := start; p <= end; p++ {
		var n int
		if err := s.QueryRowContext(ctx, `select count(*) from tunnels where node_id = ? and external_port = ? and status = 'active'`, nodeID, p).Scan(&n); err != nil {
			return 0, err
		}
		if n == 0 {
			return p, nil
		}
	}
	return 0, errors.New("no available external_port on node")
}

func (s *Store) ListTunnels(ctx context.Context, user *proto.UserInfo, nodeID string) ([]proto.TunnelInfo, error) {
	q := `select t.tunnel_id, t.user_id, t.client_id, t.node_id, t.region_id, t.protocol, t.target_addr, t.external_port,
		coalesce(nullif(n.public_domain, ''), n.addr), t.tunnel_secret, t.rate_limit_bps, t.status, t.rx_bytes, t.tx_bytes, t.expires_at, t.created_at
		from tunnels t join nodes n on n.node_id = t.node_id where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and t.user_id = ?`
		args = append(args, user.UserID)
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
	defer rows.Close()
	out := []proto.TunnelInfo{}
	for rows.Next() {
		var t proto.TunnelInfo
		var exp, created string
		if err := rows.Scan(&t.TunnelID, &t.UserID, &t.ClientID, &t.NodeID, &t.RegionID, &t.Protocol, &t.TargetAddr, &t.ExternalPort, &t.PublicHost, &t.TunnelSecret, &t.RateLimitBPS, &t.Status, &t.RxBytes, &t.TxBytes, &exp, &created); err != nil {
			return nil, err
		}
		t.ExpiresAt = parseTime(exp)
		t.CreatedAt = parseTime(created)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) AddTraffic(ctx context.Context, reports []proto.TrafficReport) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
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
		if _, err := tx.ExecContext(ctx, `update tunnels set status = 'suspended' where user_id in (
			select u.user_id from users u join user_entitlements e on e.user_id = u.user_id
			where e.monthly_traffic_max > 0 and u.user_id = tunnels.user_id and
			(select coalesce(sum(rx_bytes + tx_bytes), 0) from tunnels tt where tt.user_id = u.user_id) >= e.monthly_traffic_max
		)`); err != nil {
			return err
		}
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
	rows, err := s.QueryContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit from plans order by created_at desc`)
	if err != nil {
		return nil, err
	}
	out := []proto.PlanInfo{}
	for rows.Next() {
		var p proto.PlanInfo
		if err := rows.Scan(&p.PlanID, &p.Name, &p.Days, &p.TunnelLimit, &p.MonthlyTrafficMax, &p.DefaultRateLimit); err != nil {
			rows.Close()
			return nil, err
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
	for i := range out {
		regions, err := s.planRegions(ctx, out[i].PlanID)
		if err != nil {
			return nil, err
		}
		out[i].Regions = regions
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
	if len(p.Regions) == 0 {
		p.Regions = []string{"default"}
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.PlanInfo{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `insert into plans(plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, created_at) values(?,?,?,?,?,?,?)
		on conflict(plan_id) do update set name=excluded.name, days=excluded.days, tunnel_limit=excluded.tunnel_limit, monthly_traffic_max=excluded.monthly_traffic_max, default_rate_limit=excluded.default_rate_limit`,
		p.PlanID, p.Name, p.Days, p.TunnelLimit, p.MonthlyTrafficMax, p.DefaultRateLimit, encodeTime(time.Now().UTC())); err != nil {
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
	if in.CreatedAt.IsZero() {
		in.CreatedAt = time.Now().UTC()
	}
	_, err := s.ExecContext(ctx, `insert into audit_logs(log_id, actor_id, actor_name, action, target, ip, user_agent, created_at) values(?,?,?,?,?,?,?,?)`,
		in.LogID, in.ActorID, in.ActorName, in.Action, in.Target, in.IP, in.UserAgent, encodeTime(in.CreatedAt))
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]proto.AuditLogInfo, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.QueryContext(ctx, `select log_id, actor_id, actor_name, action, target, ip, user_agent, created_at from audit_logs order by created_at desc limit ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.AuditLogInfo{}
	for rows.Next() {
		var log proto.AuditLogInfo
		var createdAt string
		if err := rows.Scan(&log.LogID, &log.ActorID, &log.ActorName, &log.Action, &log.Target, &log.IP, &log.UserAgent, &createdAt); err != nil {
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

func (s *Store) RedeemCard(ctx context.Context, user proto.UserInfo, code string) (proto.EntitlementInfo, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	defer tx.Rollback()
	var plan proto.PlanInfo
	err = tx.QueryRowContext(ctx, `select p.plan_id, p.name, p.days, p.tunnel_limit, p.monthly_traffic_max, p.default_rate_limit
		from redeem_cards c join plans p on p.plan_id = c.plan_id where c.code = ? and c.status = 'unused'`, code).
		Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, errors.New("card not found or already redeemed")
	}
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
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
	err = tx.QueryRowContext(ctx, `select expires_at from user_entitlements where user_id = ?`, user.UserID).Scan(&currentExpires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, err
	}
	if current := parseTime(currentExpires); current.After(start) {
		start = current
	}
	expiresAt := start.AddDate(0, 0, plan.Days)
	e := proto.EntitlementInfo{UserID: user.UserID, PlanID: plan.PlanID, TunnelLimit: plan.TunnelLimit, MonthlyTrafficMax: plan.MonthlyTrafficMax, DefaultRateLimit: plan.DefaultRateLimit, Regions: regions, ExpiresAt: expiresAt}
	if _, err := tx.ExecContext(ctx, `insert into user_entitlements(user_id, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, updated_at) values(?,?,?,?,?,?,?)
		on conflict(user_id) do update set plan_id=excluded.plan_id, tunnel_limit=excluded.tunnel_limit, monthly_traffic_max=excluded.monthly_traffic_max, default_rate_limit=excluded.default_rate_limit, expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		e.UserID, e.PlanID, e.TunnelLimit, e.MonthlyTrafficMax, e.DefaultRateLimit, encodeTime(e.ExpiresAt), encodeTime(time.Now().UTC())); err != nil {
		return proto.EntitlementInfo{}, err
	}
	if _, err := tx.ExecContext(ctx, `update users set plan_id = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ? where user_id = ?`,
		e.PlanID, e.TunnelLimit, e.MonthlyTrafficMax, e.DefaultRateLimit, encodeTime(e.ExpiresAt), e.UserID); err != nil {
		return proto.EntitlementInfo{}, err
	}
	if _, err := tx.ExecContext(ctx, `update redeem_cards set status = 'redeemed', redeemed_by = ?, redeemed_at = ?, expires_at = ? where code = ?`, user.UserID, encodeTime(time.Now().UTC()), encodeTime(e.ExpiresAt), code); err != nil {
		return proto.EntitlementInfo{}, err
	}
	return e, tx.Commit()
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
