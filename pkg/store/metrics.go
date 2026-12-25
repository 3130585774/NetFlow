package store

import (
	"context"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/proto"
)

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

// SweepExpired transitions overdue pending orders to expired, closes active
// tunnels past their expires_at timestamp, and prunes old expired/revoked tokens.
func (s *Store) SweepExpired(ctx context.Context) (expiredOrders, expiredTunnels, prunedTokens int64, err error) {
	now := time.Now().UTC()
	if res, e := s.ExecContext(ctx, `update orders set status = 'expired', updated_at = ? where status = 'pending' and expires_at is not null and expires_at < ?`, now, now); e == nil {
		expiredOrders, _ = res.RowsAffected()
	} else {
		return 0, 0, 0, e
	}
	if res, e := s.ExecContext(ctx, `update tunnels set status = 'expired' where status = 'active' and expires_at < ?`, now); e == nil {
		expiredTunnels, _ = res.RowsAffected()
	} else {
		return expiredOrders, 0, 0, e
	}
	pruneCutoff := now.AddDate(0, 0, -7)
	if res, e := s.ExecContext(ctx, `delete from api_tokens where (revoked_at is not null and revoked_at < ?) or expires_at < ?`, pruneCutoff, pruneCutoff); e == nil {
		prunedTokens, _ = res.RowsAffected()
	} else {
		return expiredOrders, expiredTunnels, 0, e
	}
	return expiredOrders, expiredTunnels, prunedTokens, nil
}
