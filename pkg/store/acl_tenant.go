package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

func (s *Store) ListTenants(ctx context.Context) ([]proto.TenantInfo, error) {
	rows, err := s.QueryContext(ctx, `select tenant_id, name, status, created_at from tenants order by created_at asc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.TenantInfo{}
	for rows.Next() {
		var t proto.TenantInfo
		var created time.Time
		if err := rows.Scan(&t.TenantID, &t.Name, &t.Status, &created); err != nil {
			return nil, err
		}
		t.CreatedAt = created.UTC()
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
		on conflict(tenant_id) do update set name=excluded.name, status=excluded.status`, id, name, status, now)
	return proto.TenantInfo{TenantID: id, Name: name, Status: status, CreatedAt: now}, err
}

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
		rule.RuleID, rule.TenantID, rule.UserID, rule.TunnelID, rule.Action, rule.CIDR, rule.Protocol, rule.TargetPattern, rule.Priority, rule.Enabled, rule.Note, rule.CreatedAt)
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
		var created time.Time
		if err := rows.Scan(&r.RuleID, &r.TenantID, &r.UserID, &r.TunnelID, &r.Action, &r.CIDR, &r.Protocol, &r.TargetPattern, &r.Priority, &r.Enabled, &r.Note, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = created.UTC()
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
		in.LogID, in.TenantID, in.ActorID, in.ActorName, in.Action, in.Target, in.IP, in.UserAgent, in.CreatedAt.UTC())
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
		var createdAt time.Time
		if err := rows.Scan(&log.LogID, &log.TenantID, &log.ActorID, &log.ActorName, &log.Action, &log.Target, &log.IP, &log.UserAgent, &createdAt); err != nil {
			return nil, err
		}
		log.CreatedAt = createdAt.UTC()
		out = append(out, log)
	}
	return out, rows.Err()
}
