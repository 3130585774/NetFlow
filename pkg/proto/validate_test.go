package proto

import "testing"

func TestRegisterNodeRequestValidate(t *testing.T) {
	if err := (RegisterNodeRequest{}).Validate(); err == nil {
		t.Fatal("expected error")
	}
	if err := (RegisterNodeRequest{NodeID: "n1", Addr: "a", Token: "t"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCreateTunnelRequestValidate(t *testing.T) {
	ok := CreateTunnelRequest{ClientID: "c", NodeID: "n", Protocol: "tcp", TargetAddr: "127.0.0.1:1", ExternalPort: 1000}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	ok.Protocol = "udp"
	if err := ok.Validate(); err != nil {
		t.Fatalf("unexpected udp err: %v", err)
	}
	bad := ok
	bad.ExternalPort = 70000
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error")
	}
	bad = ok
	bad.Protocol = "icmp"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected protocol error")
	}
}
