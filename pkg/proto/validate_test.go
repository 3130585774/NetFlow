package proto

import "testing"

func TestRegisterNodeRequestValidate(t *testing.T) {
	if err := (RegisterNodeRequest{}).Validate(); err == nil {
		t.Fatal("expected error")
	}
	if err := (RegisterNodeRequest{NodeID: "n1", Addr: "a", Token: "t"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tr := range []string{"tcp", "https", "quic"} {
		if err := (RegisterNodeRequest{NodeID: "n1", Addr: "a", Token: "t", Transport: tr}).Validate(); err != nil {
			t.Fatalf("unexpected err for transport %s: %v", tr, err)
		}
	}
	if err := (RegisterNodeRequest{NodeID: "n1", Addr: "a", Token: "t", Transport: "ftp"}).Validate(); err == nil {
		t.Fatal("expected invalid transport error")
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

func TestACLRuleValidate(t *testing.T) {
	cases := []struct {
		name    string
		rule    ACLRuleInfo
		wantErr bool
	}{
		{name: "valid cidr", rule: ACLRuleInfo{Action: "allow", CIDR: "10.0.0.0/8", Protocol: "tcp"}, wantErr: false},
		{name: "valid single ip", rule: ACLRuleInfo{Action: "deny", CIDR: "1.2.3.4", Protocol: "any"}, wantErr: false},
		{name: "valid target only", rule: ACLRuleInfo{Action: "deny", TargetPattern: "*:22"}, wantErr: false},
		{name: "bad action", rule: ACLRuleInfo{Action: "drop", CIDR: "10.0.0.0/8"}, wantErr: true},
		{name: "bad protocol", rule: ACLRuleInfo{Action: "allow", CIDR: "10.0.0.0/8", Protocol: "icmp"}, wantErr: true},
		{name: "bad cidr", rule: ACLRuleInfo{Action: "allow", CIDR: "not-a-cidr"}, wantErr: true},
		{name: "empty cidr and target", rule: ACLRuleInfo{Action: "allow"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.rule.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err=%v wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestCreateOrderRequestValidate(t *testing.T) {
	if err := (CreateOrderRequest{}).Validate(); err == nil {
		t.Fatal("expected error for missing plan_id")
	}
	if err := (CreateOrderRequest{PlanID: "trial", Provider: "stripe"}).Validate(); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if err := (CreateOrderRequest{PlanID: "trial", Provider: "unknown"}).Validate(); err == nil {
		t.Fatal("expected error for unsupported provider")
	}
}
