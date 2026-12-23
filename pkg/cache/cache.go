package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/redis/go-redis/v9"
)

// NodeHeartbeat represents the short-TTL live state of a registered node.
type NodeHeartbeat struct {
	NodeID            string            `json:"node_id"`
	Addr              string            `json:"addr"`
	RegionID          string            `json:"region_id,omitempty"`
	TenantID          string            `json:"tenant_id,omitempty"`
	Transport         string            `json:"transport,omitempty"`
	TransportAddrs    map[string]string `json:"transport_addrs,omitempty"`
	ActiveConnections int               `json:"active_connections"`
	LastSeenAt        time.Time         `json:"last_seen_at"`
}

// ShortTermMetrics tracks rolling short-window rx/tx/connections per node.
type ShortTermMetrics struct {
	NodeID            string    `json:"node_id"`
	RxBytes           int64     `json:"rx_bytes"`
	TxBytes           int64     `json:"tx_bytes"`
	ActiveConnections int       `json:"active_connections"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// NodeCache caches node heartbeats, online presence, and short-term metrics.
type NodeCache interface {
	Enabled() bool
	Healthy(ctx context.Context) bool
	RecordHeartbeat(ctx context.Context, hb NodeHeartbeat) error
	GetNodeHeartbeats(ctx context.Context, nodeIDs []string) (map[string]NodeHeartbeat, error)
	RecordTraffic(ctx context.Context, nodeID string, reports []proto.TrafficReport) error
	ListShortTermMetrics(ctx context.Context) ([]ShortTermMetrics, error)
	Close() error
}

// New creates a Redis-backed NodeCache when cfg.Enabled is true (falling back
// cleanly to in-memory TTL caching when disabled or unreachable on individual ops).
func New(cfg config.Redis) NodeCache {
	nodeTTL := time.Duration(cfg.NodeTTLSeconds) * time.Second
	if nodeTTL <= 0 {
		nodeTTL = 35 * time.Second
	}
	metricsTTL := time.Duration(cfg.MetricsTTLSeconds) * time.Second
	if metricsTTL <= 0 {
		metricsTTL = 5 * time.Minute
	}
	mem := NewMemory(nodeTTL, metricsTTL)
	if !cfg.Enabled || strings.TrimSpace(cfg.Addr) == "" {
		return mem
	}
	prefix := cfg.KeyPrefix
	if prefix == "" {
		prefix = "netflow:"
	}
	cli := redis.NewClient(&redis.Options{
		Addr:         cfg.Addr,
		Password:     cfg.Password,
		DB:           cfg.DB,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})
	return &RedisCache{
		client:     cli,
		prefix:     prefix,
		nodeTTL:    nodeTTL,
		metricsTTL: metricsTTL,
		fallback:   mem,
	}
}

type RedisCache struct {
	client     *redis.Client
	prefix     string
	nodeTTL    time.Duration
	metricsTTL time.Duration
	fallback   *MemoryCache
}

func (r *RedisCache) Enabled() bool { return true }

func (r *RedisCache) Healthy(ctx context.Context) bool {
	c, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	return r.client.Ping(c).Err() == nil
}

func (r *RedisCache) hbKey(nodeID string) string      { return r.prefix + "node:hb:" + nodeID }
func (r *RedisCache) onlineKey() string               { return r.prefix + "nodes:online" }
func (r *RedisCache) metricsKey(nodeID string) string { return r.prefix + "metrics:node:" + nodeID }
func (r *RedisCache) metricsSetKey() string           { return r.prefix + "metrics:nodes" }

func (r *RedisCache) RecordHeartbeat(ctx context.Context, hb NodeHeartbeat) error {
	if hb.LastSeenAt.IsZero() {
		hb.LastSeenAt = time.Now().UTC()
	}
	_ = r.fallback.RecordHeartbeat(ctx, hb)
	raw, err := json.Marshal(hb)
	if err != nil {
		return err
	}
	pipe := r.client.Pipeline()
	pipe.Set(ctx, r.hbKey(hb.NodeID), raw, r.nodeTTL)
	pipe.ZAdd(ctx, r.onlineKey(), redis.Z{Score: float64(hb.LastSeenAt.Unix()), Member: hb.NodeID})
	cutoff := float64(time.Now().UTC().Add(-r.nodeTTL).Unix())
	pipe.ZRemRangeByScore(ctx, r.onlineKey(), "-inf", fmt.Sprintf("%f", cutoff))
	_, err = pipe.Exec(ctx)
	return err
}

func (r *RedisCache) GetNodeHeartbeats(ctx context.Context, nodeIDs []string) (map[string]NodeHeartbeat, error) {
	if len(nodeIDs) == 0 {
		return map[string]NodeHeartbeat{}, nil
	}
	keys := make([]string, len(nodeIDs))
	for i, id := range nodeIDs {
		keys[i] = r.hbKey(id)
	}
	vals, err := r.client.MGet(ctx, keys...).Result()
	if err != nil {
		return r.fallback.GetNodeHeartbeats(ctx, nodeIDs)
	}
	out := make(map[string]NodeHeartbeat, len(nodeIDs))
	for i, v := range vals {
		if v == nil {
			continue
		}
		str, ok := v.(string)
		if !ok || str == "" {
			continue
		}
		var hb NodeHeartbeat
		if json.Unmarshal([]byte(str), &hb) == nil {
			out[nodeIDs[i]] = hb
		}
	}
	return out, nil
}

func (r *RedisCache) RecordTraffic(ctx context.Context, nodeID string, reports []proto.TrafficReport) error {
	_ = r.fallback.RecordTraffic(ctx, nodeID, reports)
	if len(reports) == 0 {
		return nil
	}
	var rx, tx int64
	var active int
	for _, rep := range reports {
		rx += rep.RxBytes
		tx += rep.TxBytes
		active += rep.ActiveConnections
	}
	key := r.metricsKey(nodeID)
	now := time.Now().UTC()
	pipe := r.client.Pipeline()
	pipe.HIncrBy(ctx, key, "rx_bytes", rx)
	pipe.HIncrBy(ctx, key, "tx_bytes", tx)
	pipe.HSet(ctx, key, "active_connections", active, "updated_at", now.Format(time.RFC3339Nano))
	pipe.Expire(ctx, key, r.metricsTTL)
	pipe.SAdd(ctx, r.metricsSetKey(), nodeID)
	pipe.Expire(ctx, r.metricsSetKey(), r.metricsTTL)
	_, err := pipe.Exec(ctx)
	return err
}

func (r *RedisCache) ListShortTermMetrics(ctx context.Context) ([]ShortTermMetrics, error) {
	ids, err := r.client.SMembers(ctx, r.metricsSetKey()).Result()
	if err != nil {
		return r.fallback.ListShortTermMetrics(ctx)
	}
	sort.Strings(ids)
	out := make([]ShortTermMetrics, 0, len(ids))
	for _, id := range ids {
		m, err := r.client.HGetAll(ctx, r.metricsKey(id)).Result()
		if err != nil || len(m) == 0 {
			continue
		}
		item := ShortTermMetrics{NodeID: id}
		_, _ = fmt.Sscanf(m["rx_bytes"], "%d", &item.RxBytes)
		_, _ = fmt.Sscanf(m["tx_bytes"], "%d", &item.TxBytes)
		_, _ = fmt.Sscanf(m["active_connections"], "%d", &item.ActiveConnections)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, m["updated_at"])
		out = append(out, item)
	}
	return out, nil
}

func (r *RedisCache) Close() error {
	return r.client.Close()
}

// MemoryCache is an in-process TTL cache used when Redis is disabled or as a fallback.
type MemoryCache struct {
	mu         sync.RWMutex
	nodeTTL    time.Duration
	metricsTTL time.Duration
	heartbeats map[string]hbEntry
	metrics    map[string]metricsEntry
}

type hbEntry struct {
	val       NodeHeartbeat
	expiresAt time.Time
}

type metricsEntry struct {
	val       ShortTermMetrics
	expiresAt time.Time
}

func NewMemory(nodeTTL, metricsTTL time.Duration) *MemoryCache {
	if nodeTTL <= 0 {
		nodeTTL = 35 * time.Second
	}
	if metricsTTL <= 0 {
		metricsTTL = 5 * time.Minute
	}
	return &MemoryCache{
		nodeTTL:    nodeTTL,
		metricsTTL: metricsTTL,
		heartbeats: map[string]hbEntry{},
		metrics:    map[string]metricsEntry{},
	}
}

func (m *MemoryCache) Enabled() bool                { return false }
func (m *MemoryCache) Healthy(context.Context) bool { return true }
func (m *MemoryCache) Close() error                 { return nil }

func (m *MemoryCache) RecordHeartbeat(_ context.Context, hb NodeHeartbeat) error {
	if hb.LastSeenAt.IsZero() {
		hb.LastSeenAt = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.heartbeats[hb.NodeID] = hbEntry{val: hb, expiresAt: time.Now().UTC().Add(m.nodeTTL)}
	return nil
}

func (m *MemoryCache) GetNodeHeartbeats(_ context.Context, nodeIDs []string) (map[string]NodeHeartbeat, error) {
	now := time.Now().UTC()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]NodeHeartbeat, len(nodeIDs))
	for _, id := range nodeIDs {
		entry, ok := m.heartbeats[id]
		if !ok || now.After(entry.expiresAt) {
			continue
		}
		out[id] = entry.val
	}
	return out, nil
}

func (m *MemoryCache) RecordTraffic(_ context.Context, nodeID string, reports []proto.TrafficReport) error {
	if len(reports) == 0 {
		return nil
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.metrics[nodeID]
	if now.After(entry.expiresAt) {
		entry = metricsEntry{val: ShortTermMetrics{NodeID: nodeID}}
	}
	var active int
	for _, rep := range reports {
		entry.val.RxBytes += rep.RxBytes
		entry.val.TxBytes += rep.TxBytes
		active += rep.ActiveConnections
	}
	entry.val.NodeID = nodeID
	entry.val.ActiveConnections = active
	entry.val.UpdatedAt = now
	entry.expiresAt = now.Add(m.metricsTTL)
	m.metrics[nodeID] = entry
	return nil
}

func (m *MemoryCache) ListShortTermMetrics(_ context.Context) ([]ShortTermMetrics, error) {
	now := time.Now().UTC()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ShortTermMetrics, 0, len(m.metrics))
	for _, entry := range m.metrics {
		if now.After(entry.expiresAt) {
			continue
		}
		out = append(out, entry.val)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out, nil
}
