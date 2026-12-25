package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/acl"
	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/proto"
)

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
	var seen time.Time
	var disabledAt sql.NullTime
	err := s.QueryRowContext(ctx, `select node_id, addr, public_domain, region_id, tenant_id, port_start, port_end, last_seen_at, disabled_at from nodes where node_id = ?`, in.NodeID).
		Scan(&node.NodeID, &node.Addr, &node.PublicDomain, &node.RegionID, &node.TenantID, &node.PortStart, &node.PortEnd, &seen, &disabledAt)
	if err != nil {
		return proto.TunnelInfo{}, errors.New("node not found")
	}
	if disabledAt.Valid {
		return proto.TunnelInfo{}, errors.New("node disabled")
	}
	nodeOnline := time.Since(seen.UTC()) <= 30*time.Second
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
		ExpiresAt:    user.ExpiresAt.UTC(),
		CreatedAt:    time.Now().UTC(),
	}
	if _, err := tx.ExecContext(ctx, `insert into tunnels(tunnel_id, tenant_id, user_id, client_id, node_id, region_id, protocol, target_addr, external_port, tunnel_secret, rate_limit_bps, status, expires_at, created_at) values(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.TunnelID, t.TenantID, t.UserID, t.ClientID, t.NodeID, t.RegionID, t.Protocol, t.TargetAddr, t.ExternalPort, t.TunnelSecret, t.RateLimitBPS, t.Status, t.ExpiresAt, t.CreatedAt); err != nil {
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
		q += ` and t.node_id = ? and t.status = 'active' and n.disabled_at is null`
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
		var pubDomain, nodeAddr string
		var exp, created time.Time
		if err := rows.Scan(&t.TunnelID, &t.TenantID, &t.UserID, &t.ClientID, &t.NodeID, &t.RegionID, &t.Protocol, &t.TargetAddr, &t.ExternalPort, &pubDomain, &nodeAddr, &t.TunnelSecret, &t.RateLimitBPS, &t.Status, &t.RxBytes, &t.TxBytes, &exp, &created); err != nil {
			rows.Close()
			return nil, err
		}
		t.TenantID = normalizeTenant(t.TenantID)
		t.PublicHost = extractHost(nodeAddr)
		if pubDomain != "" {
			t.PublicHost = pubDomain
		}
		t.ExpiresAt = exp.UTC()
		t.CreatedAt = created.UTC()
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

func (s *Store) TunnelNodeID(ctx context.Context, tunnelID string) (string, error) {
	var nodeID string
	err := s.QueryRowContext(ctx, `select node_id from tunnels where tunnel_id = ?`, tunnelID).Scan(&nodeID)
	return nodeID, err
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
			r.TunnelID, minute, r.RxBytes, r.TxBytes, r.ActiveConnections); err != nil {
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
