package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

func (s *Store) entitlementForUser(ctx context.Context, userID string) (proto.EntitlementInfo, bool, error) {
	var e proto.EntitlementInfo
	var expires time.Time
	err := s.QueryRowContext(ctx, `select user_id, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at from user_entitlements where user_id = ?`, userID).
		Scan(&e.UserID, &e.PlanID, &e.TunnelLimit, &e.MonthlyTrafficMax, &e.DefaultRateLimit, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, false, nil
	}
	if err != nil {
		return proto.EntitlementInfo{}, false, err
	}
	e.ExpiresAt = expires.UTC()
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
		u.UserID, u.TenantID, username, hashPassword(password), u.Role, 0, 0, 0, u.ExpiresAt.UTC(), time.Now().UTC())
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
	now := time.Now().UTC()
	_, _ = s.ExecContext(ctx, insertIgnore(`insert into tenants(tenant_id, name, status, created_at) values(?,?,?,?)`, "(tenant_id)"), tenantID, tenantID, "active", now)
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
		u.UserID, u.TenantID, username, hashPassword(password), role, u.TunnelLimit, u.MonthlyTrafficMax, u.DefaultRateLimit, u.ExpiresAt.UTC(), now)
	return u, err
}

func (s *Store) Login(ctx context.Context, username, password string) (proto.LoginResponse, error) {
	return s.LoginWithMeta(ctx, username, password, "", "")
}

func (s *Store) LoginWithMeta(ctx context.Context, username, password, ip, userAgent string) (proto.LoginResponse, error) {
	var u proto.UserInfo
	var passHash string
	var expires time.Time
	var disabledAt sql.NullTime
	err := s.QueryRowContext(ctx, `select user_id, tenant_id, username, password_hash, role, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users where username = ?`, username).
		Scan(&u.UserID, &u.TenantID, &u.Username, &passHash, &u.Role, &u.PlanID, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt)
	if err != nil || !checkPassword(passHash, password) {
		return proto.LoginResponse{}, errors.New("invalid username or password")
	}
	if disabledAt.Valid {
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
	u.ExpiresAt = expires.UTC()
	if err := s.applyEntitlement(ctx, &u); err != nil {
		return proto.LoginResponse{}, err
	}
	token := newToken()
	now := time.Now().UTC()
	_, err = s.ExecContext(ctx, `insert into api_tokens(token_hash, user_id, expires_at, created_at, ip, user_agent) values(?,?,?,?,?,?)`,
		hashSecret(token), u.UserID, now.AddDate(0, 1, 0), now, ip, userAgent)
	if err != nil {
		return proto.LoginResponse{}, err
	}
	return proto.LoginResponse{Token: token, User: u}, nil
}

func (s *Store) UserByToken(ctx context.Context, token string) (proto.UserInfo, error) {
	var userID string
	var tokenExpires time.Time
	var revokedAt sql.NullTime
	err := s.QueryRowContext(ctx, `select user_id, expires_at, revoked_at from api_tokens where token_hash = ?`, hashSecret(token)).Scan(&userID, &tokenExpires, &revokedAt)
	if err != nil {
		return proto.UserInfo{}, errors.New("unauthorized")
	}
	if revokedAt.Valid {
		return proto.UserInfo{}, errors.New("token revoked")
	}
	if time.Now().UTC().After(tokenExpires.UTC()) {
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
	var expires time.Time
	var disabledAt sql.NullTime
	err := s.QueryRowContext(ctx, `select user_id, tenant_id, username, role, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, disabled_at from users where user_id = ?`, userID).
		Scan(&u.UserID, &u.TenantID, &u.Username, &u.Role, &u.PlanID, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt)
	u.TenantID = normalizeTenant(u.TenantID)
	u.ExpiresAt = expires.UTC()
	u.DisabledAt = fromNullTime(disabledAt)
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
		coalesce(e.expires_at, u.expires_at),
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
		var expires time.Time
		var disabledAt sql.NullTime
		if err := rows.Scan(&u.UserID, &u.TenantID, &u.Username, &u.Role, &u.PlanID, &u.TunnelLimit, &u.MonthlyTrafficMax, &u.DefaultRateLimit, &expires, &disabledAt); err != nil {
			return nil, err
		}
		u.TenantID = normalizeTenant(u.TenantID)
		u.ExpiresAt = expires.UTC()
		u.DisabledAt = fromNullTime(disabledAt)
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
	var disabledAt sql.NullTime
	if in.Disabled {
		if !u.DisabledAt.IsZero() {
			disabledAt = nullTime(u.DisabledAt)
		} else {
			disabledAt = nullTime(time.Now().UTC())
		}
	}
	now := time.Now().UTC()
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.UserInfo{}, err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, insertIgnore(`insert into tenants(tenant_id, name, status, created_at) values(?,?,?,?)`, "(tenant_id)"), tenantID, tenantID, "active", now)
	if strings.TrimSpace(in.Password) != "" {
		if _, err := tx.ExecContext(ctx, `update users set tenant_id = ?, username = ?, password_hash = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, disabled_at = ? where user_id = ?`,
			tenantID, username, hashPassword(in.Password), in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, expiresAt, disabledAt, userID); err != nil {
			return proto.UserInfo{}, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `update users set tenant_id = ?, username = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, disabled_at = ? where user_id = ?`,
			tenantID, username, in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, expiresAt, disabledAt, userID); err != nil {
			return proto.UserInfo{}, err
		}
	}
	if in.Disabled {
		_, _ = tx.ExecContext(ctx, `update api_tokens set revoked_at = ? where user_id = ? and revoked_at is null`, now, userID)
		_, _ = tx.ExecContext(ctx, `update tunnels set status = 'closed' where user_id = ? and status = 'active'`, userID)
	}
	_, _ = tx.ExecContext(ctx, `update user_entitlements set tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ?, updated_at = ? where user_id = ?`,
		in.TunnelLimit, in.MonthlyTrafficMax, in.DefaultRateLimit, expiresAt, now, userID)
	if err := tx.Commit(); err != nil {
		return proto.UserInfo{}, err
	}
	return s.UserByIDAllowDisabled(ctx, userID)
}

func (s *Store) DisableUser(ctx context.Context, userID string) error {
	now := time.Now().UTC()
	res, err := s.ExecContext(ctx, `update users set disabled_at = ? where user_id = ? and disabled_at is null`, now, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("user not found or already disabled")
	}
	_, _ = s.ExecContext(ctx, `update api_tokens set revoked_at = ? where user_id = ? and revoked_at is null`, now, userID)
	_, _ = s.ExecContext(ctx, `update tunnels set status = 'closed' where user_id = ? and status = 'active'`, userID)
	return nil
}

func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	now := time.Now().UTC()
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, `update api_tokens set revoked_at = ? where user_id = ? and revoked_at is null`, now, userID)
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

func (s *Store) RevokeToken(ctx context.Context, token string) error {
	res, err := s.ExecContext(ctx, `update api_tokens set revoked_at = ? where token_hash = ? and revoked_at is null`, time.Now().UTC(), hashSecret(token))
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
		var expiresAt, createdAt time.Time
		var revokedAt sql.NullTime
		if err := rows.Scan(&sess.TokenHash, &expiresAt, &createdAt, &revokedAt, &sess.IP, &sess.UserAgent); err != nil {
			return nil, err
		}
		if len(sess.TokenHash) > 12 {
			sess.TokenHash = sess.TokenHash[:12]
		}
		sess.ExpiresAt = expiresAt.UTC()
		sess.CreatedAt = createdAt.UTC()
		sess.RevokedAt = fromNullTime(revokedAt)
		out = append(out, sess)
	}
	return out, rows.Err()
}
