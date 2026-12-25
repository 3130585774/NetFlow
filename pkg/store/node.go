package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/proto"
)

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
	now := time.Now().UTC()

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
	var tokenHash string
	var disabledAt sql.NullTime
	err := s.QueryRowContext(ctx, `select token_hash, disabled_at from nodes where node_id = ?`, nodeID).Scan(&tokenHash, &disabledAt)
	if err != nil || disabledAt.Valid {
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
		q += ` where disabled_at is null and (tenant_id = '' or tenant_id = ?) and region_id in (` + strings.TrimRight(strings.Repeat("?,", len(user.Regions)), ",") + `)`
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
		var seen time.Time
		var disabledAt sql.NullTime
		var caps, addrsRaw string
		if err := rows.Scan(&n.NodeID, &n.Addr, &n.PublicDomain, &n.RegionID, &n.TenantID, &n.Transport, &addrsRaw, &n.ActiveConnections, &n.PortStart, &n.PortEnd, &seen, &caps, &disabledAt); err != nil {
			return nil, err
		}
		n.LastSeenAt = seen.UTC()
		n.DisabledAt = fromNullTime(disabledAt)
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
		if disabledAt.Valid {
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

func (s *Store) DisableNode(ctx context.Context, nodeID string) error {
	res, err := s.ExecContext(ctx, `update nodes set disabled_at = ? where node_id = ? and disabled_at is null`, time.Now().UTC(), nodeID)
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
