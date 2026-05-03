package registry

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

type Memory struct {
	mu        sync.RWMutex
	nodes     map[string]proto.NodeInfo
	tunnels   map[string]proto.TunnelInfo
	portStart int
	portEnd   int
}

func NewMemory() *Memory { return NewMemoryWithPortRange(20000, 30000) }

func NewMemoryWithPortRange(start, end int) *Memory {
	return &Memory{nodes: map[string]proto.NodeInfo{}, tunnels: map[string]proto.TunnelInfo{}, portStart: start, portEnd: end}
}

func (m *Memory) UpsertNode(node proto.NodeInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	node.LastSeenAt = time.Now().UTC()
	m.nodes[node.NodeID] = node
}
func (m *Memory) ListNodes() []proto.NodeInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]proto.NodeInfo, 0, len(m.nodes))
	for _, n := range m.nodes {
		out = append(out, n)
	}
	return out
}

func (m *Memory) CreateTunnel(in proto.TunnelInfo) (proto.TunnelInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.nodes[in.NodeID]; !ok {
		return proto.TunnelInfo{}, errors.New("node not found")
	}
	if in.ExternalPort == 0 {
		p, err := m.allocatePortLocked(in.NodeID)
		if err != nil {
			return proto.TunnelInfo{}, err
		}
		in.ExternalPort = p
	}
	if in.ExternalPort < 0 {
		return proto.TunnelInfo{}, errors.New("invalid external_port")
	}
	for _, t := range m.tunnels {
		if t.NodeID == in.NodeID && t.ExternalPort == in.ExternalPort {
			return proto.TunnelInfo{}, errors.New("external_port already allocated on this node")
		}
	}
	id := fmt.Sprintf("%s-%d", in.NodeID, time.Now().UnixNano())
	in.TunnelID = id
	in.CreatedAt = time.Now().UTC()
	m.tunnels[id] = in
	return in, nil
}

func (m *Memory) allocatePortLocked(nodeID string) (int, error) {
	for p := m.portStart; p <= m.portEnd; p++ {
		used := false
		for _, t := range m.tunnels {
			if t.NodeID == nodeID && t.ExternalPort == p {
				used = true
				break
			}
		}
		if !used {
			return p, nil
		}
	}
	return 0, errors.New("no available external_port on node")
}

func (m *Memory) ListTunnels() []proto.TunnelInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]proto.TunnelInfo, 0, len(m.tunnels))
	for _, t := range m.tunnels {
		out = append(out, t)
	}
	return out
}
func (m *Memory) ListTunnelsByNode(nodeID string) []proto.TunnelInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]proto.TunnelInfo, 0)
	for _, t := range m.tunnels {
		if t.NodeID == nodeID {
			out = append(out, t)
		}
	}
	return out
}
