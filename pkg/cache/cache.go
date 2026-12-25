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

// NodeEvent signals that tunnel or ACL configuration for a node (or all nodes
// when NodeID == "*") has changed and should be synchronized immediately.
type NodeEvent struct {
	NodeID string `json:"node_id"`
	Reason string `json:"reason"`
}

// NodeCache caches node heartbeats, short-term metrics, distributed rate limits,
// and real-time node change events across Center replicas.
type NodeCache interface {
	Enabled() bool
	Healthy(ctx context.Context) bool
	RecordHeartbeat(ctx context.Context, hb NodeHeartbeat) error
	GetNodeHeartbeats(ctx context.Context, nodeIDs []string) (map[string]NodeHeartbeat, error)
	RecordTraffic(ctx context.Context, nodeID string, reports []proto.TrafficReport) error
	ListShortTermMetrics(ctx context.Context) ([]ShortTermMetrics, error)
	AllowRate(ctx context.Context, key string, limit int, window time.Duration) (bool, error)
	PublishNodeEvent(ctx context.Context, evt NodeEvent) error
	SubscribeNodeEvents(ctx context.Context) (<-chan NodeEvent, func())
	Close() error
}

// atomicRateLimitScript increments a fixed-window counter and sets its TTL
// atomically on first creation. Returns 1 if allowed, 0 if rate-limited.
var atomicRateLimitScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
if current <= tonumber(ARGV[2]) then
	return 1
end
return 0
`)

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
func (r *RedisCache) rateKey(key string) string       { return r.prefix + "rl:" + key }
func (r *RedisCache) eventsChannel() string           { return r.prefix + "events:nodes" }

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

func (r *RedisCache) AllowRate(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	if limit <= 0 {
		return true, nil
	}
	if window <= 0 {
		window = 10 * time.Second
	}
	res, err := atomicRateLimitScript.Run(ctx, r.client, []string{r.rateKey(key)}, window.Milliseconds(), limit).Int()
	if err != nil {
		allowed, _ := r.fallback.AllowRate(ctx, key, limit, window)
		return allowed, err
	}
	return res == 1, nil
}

func (r *RedisCache) PublishNodeEvent(ctx context.Context, evt NodeEvent) error {
	raw, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	if err := r.client.Publish(ctx, r.eventsChannel(), raw).Err(); err != nil {
		_ = r.fallback.PublishNodeEvent(ctx, evt)
		return err
	}
	return nil
}

func (r *RedisCache) SubscribeNodeEvents(ctx context.Context) (<-chan NodeEvent, func()) {
	subCtx, cancel := context.WithCancel(ctx)
	out := make(chan NodeEvent, 64)

	// Also listen to fallback in-process events in case Redis publish failed.
	fbCh, fbCancel := r.fallback.SubscribeNodeEvents(subCtx)
	ps := r.client.Subscribe(subCtx, r.eventsChannel())

	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			fbCancel()
			_ = ps.Close()
		})
	}

	go func() {
		defer close(out)
		defer stop()
		redisCh := ps.Channel()
		for {
			select {
			case <-subCtx.Done():
				return
			case evt, ok := <-fbCh:
				if !ok {
					fbCh = nil
					continue
				}
				select {
				case out <- evt:
				default:
				}
			case msg, ok := <-redisCh:
				if !ok {
					// Redis pubsub closed; keep fallback active until canceled.
					redisCh = nil
					if fbCh == nil {
						return
					}
					continue
				}
				var evt NodeEvent
				if json.Unmarshal([]byte(msg.Payload), &evt) == nil {
					select {
					case out <- evt:
					default:
					}
				}
			}
		}
	}()
	return out, stop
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
	rates      map[string]rateEntry
	subs       map[chan NodeEvent]struct{}
}

type hbEntry struct {
	val       NodeHeartbeat
	expiresAt time.Time
}

type metricsEntry struct {
	val       ShortTermMetrics
	expiresAt time.Time
}

type rateEntry struct {
	count     int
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
		rates:      map[string]rateEntry{},
		subs:       map[chan NodeEvent]struct{}{},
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

func (m *MemoryCache) AllowRate(_ context.Context, key string, limit int, window time.Duration) (bool, error) {
	if limit <= 0 {
		return true, nil
	}
	if window <= 0 {
		window = 10 * time.Second
	}
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.rates) > 4096 {
		for k, e := range m.rates {
			if now.After(e.expiresAt) {
				delete(m.rates, k)
			}
		}
	}
	entry, ok := m.rates[key]
	if !ok || now.After(entry.expiresAt) {
		entry = rateEntry{count: 0, expiresAt: now.Add(window)}
	}
	entry.count++
	m.rates[key] = entry
	return entry.count <= limit, nil
}

func (m *MemoryCache) PublishNodeEvent(_ context.Context, evt NodeEvent) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for ch := range m.subs {
		select {
		case ch <- evt:
		default:
		}
	}
	return nil
}

func (m *MemoryCache) SubscribeNodeEvents(ctx context.Context) (<-chan NodeEvent, func()) {
	ch := make(chan NodeEvent, 64)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()

	var once sync.Once
	stop := func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subs, ch)
			m.mu.Unlock()
			close(ch)
		})
	}
	go func() {
		<-ctx.Done()
		stop()
	}()
	return ch, stop
}
