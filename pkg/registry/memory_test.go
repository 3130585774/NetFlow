package registry

import (
	"testing"

	"github.com/3130585774/netflow/pkg/proto"
)

func TestCreateTunnelRequiresNode(t *testing.T) {
	r := NewMemory()
	_, err := r.CreateTunnel(proto.TunnelInfo{NodeID: "n1", ExternalPort: 1000})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCreateTunnelSuccess(t *testing.T) {
	r := NewMemory()
	r.UpsertNode(proto.NodeInfo{NodeID: "n1", Addr: "127.0.0.1"})
	out, err := r.CreateTunnel(proto.TunnelInfo{NodeID: "n1", ClientID: "c1", ExternalPort: 19000, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if out.TunnelID == "" {
		t.Fatal("tunnel id empty")
	}
	if len(r.ListTunnels()) != 1 {
		t.Fatal("expected one tunnel")
	}
}

func TestCreateTunnelRejectsDuplicateExternalPortPerNode(t *testing.T) {
	r := NewMemory()
	r.UpsertNode(proto.NodeInfo{NodeID: "n1", Addr: "127.0.0.1"})
	_, _ = r.CreateTunnel(proto.TunnelInfo{NodeID: "n1", ClientID: "c1", ExternalPort: 19000, Protocol: "tcp", TargetAddr: "127.0.0.1:8080"})
	_, err := r.CreateTunnel(proto.TunnelInfo{NodeID: "n1", ClientID: "c2", ExternalPort: 19000, Protocol: "tcp", TargetAddr: "127.0.0.1:9000"})
	if err == nil {
		t.Fatal("expected duplicate port error")
	}
}
