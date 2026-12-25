package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const migrationLockID int64 = 847291042

type migration struct {
	version int
	name    string
	apply   func(ctx context.Context, s *Store) error
}

var schemaMigrations = []migration{
	{version: 1, name: "baseline_schema", apply: migrateV1Baseline},
	{version: 2, name: "legacy_columns_and_types", apply: migrateV2LegacyColumns},
	{version: 3, name: "convert_text_timestamps_to_timestamptz", apply: migrateV3Timestamptz},
	{version: 4, name: "indexes_and_constraints", apply: migrateV4Indexes},
}

// SchemaVersion returns the highest applied migration version recorded in schema_migrations.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	if err := s.QueryRowContext(ctx, `select coalesce(max(version), 0) from schema_migrations`).Scan(&v); err != nil {
		return 0, err
	}
	return v, nil
}

func (s *Store) migrate(ctx context.Context) error {
	// Serialize DDL across concurrent center replicas on startup.
	if _, err := s.ExecContext(ctx, `select pg_advisory_lock(?)`, migrationLockID); err != nil {
		return err
	}
	defer func() {
		_, _ = s.ExecContext(context.Background(), `select pg_advisory_unlock(?)`, migrationLockID)
	}()

	if _, err := s.ExecContext(ctx, `create table if not exists schema_migrations (
		version integer primary key,
		name text not null,
		applied_at timestamptz not null default now()
	)`); err != nil {
		return err
	}

	applied := map[int]bool{}
	rows, err := s.QueryContext(ctx, `select version from schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	_ = rows.Close()

	for _, m := range schemaMigrations {
		if applied[m.version] {
			continue
		}
		if err := m.apply(ctx, s); err != nil {
			return fmt.Errorf("migration v%d (%s): %w", m.version, m.name, err)
		}
		if _, err := s.ExecContext(ctx, insertIgnore(`insert into schema_migrations(version, name, applied_at) values(?,?,?)`, "(version)"),
			m.version, m.name, time.Now().UTC()); err != nil {
			return err
		}
	}
	return s.ensureDefaults(ctx)
}

func migrateV1Baseline(ctx context.Context, s *Store) error {
	stmts := []string{
		`create table if not exists tenants (
			tenant_id text primary key,
			name text not null,
			status text not null default 'active',
			created_at timestamptz not null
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
			expires_at timestamptz not null,
			created_at timestamptz not null,
			disabled_at timestamptz
		)`,
		`create table if not exists api_tokens (
			token_hash text primary key,
			user_id text not null,
			expires_at timestamptz not null,
			created_at timestamptz not null,
			revoked_at timestamptz,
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
			last_seen_at timestamptz not null,
			capabilities text not null default 'tcp,udp',
			disabled_at timestamptz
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
			expires_at timestamptz not null,
			created_at timestamptz not null
		)`,
		`create table if not exists traffic_minutes (
			tunnel_id text not null,
			minute timestamptz not null,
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
			created_at timestamptz not null
		)`,
		`create table if not exists regions (
			region_id text primary key,
			name text not null,
			created_at timestamptz not null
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
			created_at timestamptz not null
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
			redeemed_at timestamptz,
			expires_at timestamptz,
			created_at timestamptz not null
		)`,
		`create table if not exists user_entitlements (
			user_id text primary key,
			plan_id text not null,
			tunnel_limit integer not null,
			monthly_traffic_max bigint not null,
			default_rate_limit bigint not null,
			expires_at timestamptz not null,
			updated_at timestamptz not null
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
			created_at timestamptz not null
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
			paid_at timestamptz,
			expires_at timestamptz,
			created_at timestamptz not null,
			updated_at timestamptz not null
		)`,
		`create table if not exists payment_webhook_events (
			event_id text primary key,
			provider text not null,
			order_id text not null,
			event_type text not null,
			created_at timestamptz not null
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
			created_at timestamptz not null
		)`,
	}
	for _, stmt := range stmts {
		if _, err := s.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func migrateV2LegacyColumns(ctx context.Context, s *Store) error {
	// Idempotently ensure columns exist when upgrading older pre-v1 databases.
	for _, stmt := range []string{
		`alter table users add column if not exists tenant_id text not null default 'default'`,
		`alter table users add column if not exists plan_id text not null default ''`,
		`alter table users add column if not exists disabled_at timestamptz`,
		`alter table api_tokens add column if not exists revoked_at timestamptz`,
		`alter table api_tokens add column if not exists ip text not null default ''`,
		`alter table api_tokens add column if not exists user_agent text not null default ''`,
		`alter table nodes add column if not exists public_domain text not null default ''`,
		`alter table nodes add column if not exists region_id text not null default 'default'`,
		`alter table nodes add column if not exists tenant_id text not null default ''`,
		`alter table nodes add column if not exists token_hash text not null default ''`,
		`alter table nodes add column if not exists transport text not null default 'tcp'`,
		`alter table nodes add column if not exists transport_addrs text not null default '{}'`,
		`alter table nodes add column if not exists active_connections integer not null default 0`,
		`alter table nodes add column if not exists capabilities text not null default 'tcp,udp'`,
		`alter table nodes add column if not exists disabled_at timestamptz`,
		`alter table tunnels add column if not exists tenant_id text not null default 'default'`,
		`alter table tunnels add column if not exists region_id text not null default 'default'`,
		`alter table tunnels add column if not exists rx_bytes bigint not null default 0`,
		`alter table tunnels add column if not exists tx_bytes bigint not null default 0`,
		`alter table plans add column if not exists price_cents bigint not null default 0`,
		`alter table plans add column if not exists currency text not null default 'CNY'`,
		`alter table billing_records add column if not exists tenant_id text not null default 'default'`,
		`alter table audit_logs add column if not exists tenant_id text not null default 'default'`,
	} {
		if _, err := s.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	_, _ = s.ExecContext(ctx, `create extension if not exists pgcrypto`)
	for _, table := range []string{"users", "api_tokens", "nodes", "tunnels", "redeem_cards"} {
		_, _ = s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column id add generated by default as identity`, table))
		_, _ = s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column id set default gen_random_uuid()`, table))
		_, _ = s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column id set default gen_random_uuid()::text`, table))
	}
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
	return nil
}

type tsColumnSpec struct {
	table    string
	column   string
	nullable bool
}

// migrateV3Timestamptz converts legacy text-encoded RFC3339Nano timestamp
// columns into native PostgreSQL timestamptz so SQL ordering and index scans
// never suffer from variable-width nanosecond string comparison bugs.
func migrateV3Timestamptz(ctx context.Context, s *Store) error {
	specs := []tsColumnSpec{
		{"tenants", "created_at", false},
		{"users", "expires_at", false},
		{"users", "created_at", false},
		{"users", "disabled_at", true},
		{"api_tokens", "expires_at", false},
		{"api_tokens", "created_at", false},
		{"api_tokens", "revoked_at", true},
		{"nodes", "last_seen_at", false},
		{"nodes", "disabled_at", true},
		{"tunnels", "expires_at", false},
		{"tunnels", "created_at", false},
		{"traffic_minutes", "minute", false},
		{"billing_records", "created_at", false},
		{"regions", "created_at", false},
		{"plans", "created_at", false},
		{"redeem_cards", "redeemed_at", true},
		{"redeem_cards", "expires_at", true},
		{"redeem_cards", "created_at", false},
		{"user_entitlements", "expires_at", false},
		{"user_entitlements", "updated_at", false},
		{"acl_rules", "created_at", false},
		{"orders", "paid_at", true},
		{"orders", "expires_at", true},
		{"orders", "created_at", false},
		{"orders", "updated_at", false},
		{"payment_webhook_events", "created_at", false},
		{"audit_logs", "created_at", false},
	}

	for _, col := range specs {
		var dataType string
		err := s.QueryRowContext(ctx, `select data_type from information_schema.columns where table_schema = current_schema() and table_name = ? and column_name = ?`,
			col.table, col.column).Scan(&dataType)
		if err != nil {
			continue
		}
		if strings.Contains(strings.ToLower(dataType), "timestamp") {
			continue
		}
		if _, err := s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column %s drop default`, col.table, col.column)); err != nil {
			return err
		}
		if col.nullable {
			if _, err := s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column %s drop not null`, col.table, col.column)); err != nil {
				return err
			}
			if _, err := s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column %s type timestamptz using nullif(trim(%s), '')::timestamptz`, col.table, col.column, col.column)); err != nil {
				return err
			}
		} else {
			if _, err := s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column %s type timestamptz using coalesce(nullif(trim(%s), '')::timestamptz, '1970-01-01T00:00:00Z'::timestamptz)`, col.table, col.column, col.column)); err != nil {
				return err
			}
			if _, err := s.ExecContext(ctx, fmt.Sprintf(`alter table %s alter column %s set not null`, col.table, col.column)); err != nil {
				return err
			}
		}
	}
	return nil
}

func migrateV4Indexes(ctx context.Context, s *Store) error {
	// Replace legacy unconditional unique(node_id, external_port) constraint with a
	// partial unique index so closed/suspended tunnels release their ports cleanly.
	_, _ = s.ExecContext(ctx, `alter table tunnels drop constraint if exists tunnels_node_id_external_port_key`)
	for _, stmt := range []string{
		`create unique index if not exists idx_tunnels_active_node_port on tunnels(node_id, external_port) where status = 'active'`,
		`create index if not exists idx_tunnels_active_expires on tunnels(expires_at) where status = 'active'`,
		`create index if not exists idx_orders_pending_expires on orders(expires_at) where status = 'pending'`,
		`create index if not exists idx_api_tokens_expires on api_tokens(expires_at)`,
		`create index if not exists idx_nodes_last_seen on nodes(last_seen_at)`,
		`create index if not exists idx_acl_rules_tenant on acl_rules(tenant_id, user_id, tunnel_id)`,
		`create index if not exists idx_orders_user on orders(user_id, created_at)`,
	} {
		if _, err := s.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureDefaults(ctx context.Context) error {
	now := time.Now().UTC()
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
