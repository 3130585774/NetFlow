package acl

import (
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	"github.com/3130585774/netflow/pkg/proto"
)

// CompiledSet is an immutable, pre-parsed, priority-sorted ACL matcher designed
// for zero-allocation hot-path IP/protocol checks on data-plane nodes.
type CompiledSet struct {
	ipRules  []compiledIPRule
	hasAllow [3]bool // 0=any, 1=tcp, 2=udp
}

type compiledIPRule struct {
	rule     proto.ACLRuleInfo
	prefix   netip.Prefix
	protoKey uint8 // 0=any, 1=tcp, 2=udp
	allow    bool
}

const (
	protoAny uint8 = 0
	protoTCP uint8 = 1
	protoUDP uint8 = 2
)

func protoCode(p string) uint8 {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "tcp":
		return protoTCP
	case "udp":
		return protoUDP
	default:
		return protoAny
	}
}

// Compile pre-parses CIDR prefixes and sorts rules once so packet/connection
// hot-path evaluations avoid per-call sorting, parsing, and heap allocations.
func Compile(rules []proto.ACLRuleInfo) *CompiledSet {
	if len(rules) == 0 {
		return &CompiledSet{}
	}
	applicable := make([]proto.ACLRuleInfo, 0, len(rules))
	for _, r := range rules {
		if !r.Enabled || strings.TrimSpace(r.CIDR) == "" {
			continue
		}
		applicable = append(applicable, r)
	}
	if len(applicable) == 0 {
		return &CompiledSet{}
	}
	sortRules(applicable)
	cs := &CompiledSet{
		ipRules: make([]compiledIPRule, 0, len(applicable)),
	}
	for _, r := range applicable {
		prefix, err := parsePrefix(r.CIDR)
		if err != nil {
			continue
		}
		pk := protoCode(r.Protocol)
		allow := strings.EqualFold(r.Action, "allow")
		cs.ipRules = append(cs.ipRules, compiledIPRule{
			rule:     r,
			prefix:   prefix,
			protoKey: pk,
			allow:    allow,
		})
		if allow {
			cs.hasAllow[pk] = true
		}
	}
	return cs
}

// AllowsAddr evaluates a pre-parsed netip.Addr with zero heap allocations.
func (c *CompiledSet) AllowsAddr(ip netip.Addr, protocol string) bool {
	if c == nil || len(c.ipRules) == 0 {
		return true
	}
	ip = ip.Unmap()
	pk := protoCode(protocol)
	matchedAnyRule := false
	for i := range c.ipRules {
		r := &c.ipRules[i]
		if r.protoKey != protoAny && pk != protoAny && r.protoKey != pk {
			continue
		}
		matchedAnyRule = true
		if r.prefix.Contains(ip) {
			return r.allow
		}
	}
	if !matchedAnyRule {
		return true
	}
	if c.hasAllow[protoAny] || (pk != protoAny && c.hasAllow[pk]) {
		return false
	}
	return true
}

// AllowsRemote evaluates a remote address string ("ip:port" or "ip") using the
// precompiled matcher.
func (c *CompiledSet) AllowsRemote(remoteAddr, protocol string) bool {
	if c == nil || len(c.ipRules) == 0 {
		return true
	}
	ip, ok := parseAddr(remoteAddr)
	if !ok {
		return false
	}
	return c.AllowsAddr(ip, protocol)
}

// EvaluateIP checks whether a remote public peer address and protocol are
// permitted by the provided ACL rules.
func EvaluateIP(rules []proto.ACLRuleInfo, remoteAddr, protocol string) (bool, *proto.ACLRuleInfo) {
	ip, ok := parseAddr(remoteAddr)
	if !ok {
		return false, nil
	}
	cs := Compile(rules)
	if len(cs.ipRules) == 0 {
		return true, nil
	}
	pk := protoCode(protocol)
	matchedAnyRule := false
	for i := range cs.ipRules {
		r := &cs.ipRules[i]
		if r.protoKey != protoAny && pk != protoAny && r.protoKey != pk {
			continue
		}
		matchedAnyRule = true
		if r.prefix.Contains(ip) {
			matched := r.rule
			return r.allow, &matched
		}
	}
	if !matchedAnyRule {
		return true, nil
	}
	if cs.hasAllow[protoAny] || (pk != protoAny && cs.hasAllow[pk]) {
		return false, nil
	}
	return true, nil
}

// EvaluateTarget validates a tunnel's local target address and protocol against
// target_pattern ACL rules (for example "127.0.0.1:*", "*:22", "10.0.0.0/8:8080").
func EvaluateTarget(rules []proto.ACLRuleInfo, targetAddr, protocol string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(targetAddr))
	if err != nil {
		host = strings.TrimSpace(targetAddr)
		port = ""
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	applicable := make([]proto.ACLRuleInfo, 0, len(rules))
	hasAllow := false
	for _, r := range rules {
		if !r.Enabled || strings.TrimSpace(r.TargetPattern) == "" {
			continue
		}
		rp := strings.ToLower(strings.TrimSpace(r.Protocol))
		if rp != "" && rp != "any" && protocol != "" && rp != protocol {
			continue
		}
		if strings.EqualFold(r.Action, "allow") {
			hasAllow = true
		}
		applicable = append(applicable, r)
	}
	if len(applicable) == 0 {
		return nil
	}
	sortRules(applicable)
	for _, r := range applicable {
		if matchTargetPattern(r.TargetPattern, host, port) {
			if strings.EqualFold(r.Action, "allow") {
				return nil
			}
			return fmt.Errorf("target %s denied by ACL rule %s", targetAddr, r.RuleID)
		}
	}
	if hasAllow {
		return fmt.Errorf("target %s is not permitted by ACL allowlist", targetAddr)
	}
	return nil
}

func sortRules(rules []proto.ACLRuleInfo) {
	sort.SliceStable(rules, func(i, j int) bool {
		if rules[i].Priority != rules[j].Priority {
			return rules[i].Priority < rules[j].Priority
		}
		iScoped := rules[i].TunnelID != ""
		jScoped := rules[j].TunnelID != ""
		if iScoped != jScoped {
			return iScoped
		}
		return rules[i].RuleID < rules[j].RuleID
	})
}

func parseAddr(raw string) (netip.Addr, bool) {
	raw = strings.TrimSpace(raw)
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		return ap.Addr().Unmap(), true
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

func parsePrefix(raw string) (netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if p, err := netip.ParsePrefix(raw); err == nil {
		return p.Masked(), nil
	}
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, err
	}
	ip = ip.Unmap()
	return netip.PrefixFrom(ip, ip.BitLen()), nil
}

func matchTargetPattern(pattern, host, port string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "*" || pattern == "*:*" {
		return true
	}
	patHost, patPort, err := net.SplitHostPort(pattern)
	if err != nil {
		patHost = pattern
		patPort = "*"
	}
	if patPort != "*" && patPort != "" && patPort != port {
		return false
	}
	if patHost == "*" || patHost == "" {
		return true
	}
	if strings.EqualFold(patHost, host) {
		return true
	}
	if prefix, err := parsePrefix(patHost); err == nil {
		if ip, ok := parseAddr(host); ok {
			return prefix.Contains(ip)
		}
	}
	return false
}
