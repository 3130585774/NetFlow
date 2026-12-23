package acl

import (
	"net/netip"
	"testing"

	"github.com/3130585774/netflow/pkg/proto"
)

func TestEvaluateIP(t *testing.T) {
	cases := []struct {
		name     string
		rules    []proto.ACLRuleInfo
		remote   string
		protocol string
		want     bool
	}{
		{
			name:     "no rules allows by default",
			rules:    nil,
			remote:   "203.0.113.10:54321",
			protocol: "tcp",
			want:     true,
		},
		{
			name: "denylist blocks matching cidr and allows others",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r1", Action: "deny", CIDR: "203.0.113.0/24", Protocol: "any", Priority: 10, Enabled: true},
			},
			remote:   "203.0.113.42:1234",
			protocol: "tcp",
			want:     false,
		},
		{
			name: "denylist allows non-matching ip",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r1", Action: "deny", CIDR: "203.0.113.0/24", Protocol: "any", Priority: 10, Enabled: true},
			},
			remote:   "198.51.100.5:1234",
			protocol: "tcp",
			want:     true,
		},
		{
			name: "allowlist allows matching ip and denies others",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r1", Action: "allow", CIDR: "10.0.0.0/8", Protocol: "tcp", Priority: 20, Enabled: true},
			},
			remote:   "10.1.2.3:8080",
			protocol: "tcp",
			want:     true,
		},
		{
			name: "allowlist rejects non-matching ip",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r1", Action: "allow", CIDR: "10.0.0.0/8", Protocol: "tcp", Priority: 20, Enabled: true},
			},
			remote:   "192.168.1.5:8080",
			protocol: "tcp",
			want:     false,
		},
		{
			name: "higher priority deny overrides broader allow",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r-allow", Action: "allow", CIDR: "10.0.0.0/8", Protocol: "any", Priority: 100, Enabled: true},
				{RuleID: "r-deny", Action: "deny", CIDR: "10.0.0.9/32", Protocol: "any", Priority: 10, Enabled: true},
			},
			remote:   "10.0.0.9:9999",
			protocol: "udp",
			want:     false,
		},
		{
			name: "disabled rule is ignored",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r1", Action: "deny", CIDR: "0.0.0.0/0", Protocol: "any", Priority: 1, Enabled: false},
			},
			remote:   "1.2.3.4:1234",
			protocol: "tcp",
			want:     true,
		},
		{
			name: "protocol scoped rule ignored for other protocol",
			rules: []proto.ACLRuleInfo{
				{RuleID: "r1", Action: "deny", CIDR: "0.0.0.0/0", Protocol: "udp", Priority: 1, Enabled: true},
			},
			remote:   "1.2.3.4:1234",
			protocol: "tcp",
			want:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := EvaluateIP(tc.rules, tc.remote, tc.protocol)
			if got != tc.want {
				t.Fatalf("EvaluateIP(%s, %s) = %v, want %v", tc.remote, tc.protocol, got, tc.want)
			}
		})
	}
}

func TestEvaluateTarget(t *testing.T) {
	rules := []proto.ACLRuleInfo{
		{RuleID: "deny-ssh", Action: "deny", TargetPattern: "*:22", Protocol: "tcp", Priority: 10, Enabled: true},
		{RuleID: "allow-local", Action: "allow", TargetPattern: "127.0.0.0/8:*", Protocol: "any", Priority: 20, Enabled: true},
	}
	if err := EvaluateTarget(rules, "127.0.0.1:8080", "tcp"); err != nil {
		t.Fatalf("expected localhost:8080 allowed, got %v", err)
	}
	if err := EvaluateTarget(rules, "127.0.0.1:22", "tcp"); err == nil {
		t.Fatal("expected port 22 denied")
	}
	if err := EvaluateTarget(rules, "192.168.1.10:8080", "tcp"); err == nil {
		t.Fatal("expected non-allowlisted target denied")
	}
}

func BenchmarkCompiledSetAllowsAddr(b *testing.B) {
	cs := Compile([]proto.ACLRuleInfo{
		{RuleID: "r1", Action: "deny", CIDR: "198.51.100.0/24", Protocol: "any", Priority: 10, Enabled: true},
		{RuleID: "r2", Action: "allow", CIDR: "10.0.0.0/8", Protocol: "udp", Priority: 20, Enabled: true},
		{RuleID: "r3", Action: "allow", CIDR: "172.16.0.0/12", Protocol: "any", Priority: 30, Enabled: true},
	})
	ip := parseAddrMust("10.1.2.3")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !cs.AllowsAddr(ip, "udp") {
			b.Fatal("expected allow")
		}
	}
}

func parseAddrMust(s string) netip.Addr {
	a, _ := parseAddr(s)
	return a
}
