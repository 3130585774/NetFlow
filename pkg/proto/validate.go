package proto

import (
	"errors"
	"net/netip"
	"strings"
)

func (r RegisterNodeRequest) Validate() error {
	if r.NodeID == "" || r.Addr == "" || r.Token == "" {
		return errors.New("node_id, addr and token are required")
	}
	if (r.PortStart == 0) != (r.PortEnd == 0) || r.PortStart < 0 || r.PortEnd < 0 || (r.PortStart > 0 && r.PortStart > r.PortEnd) {
		return errors.New("invalid node port range")
	}
	if r.Transport != "" {
		switch strings.ToLower(r.Transport) {
		case "tcp", "https", "quic":
		default:
			return errors.New("transport must be tcp, https, or quic")
		}
	}
	return nil
}

func (r CreateTunnelRequest) Validate() error {
	if r.ClientID == "" || r.NodeID == "" || r.Protocol == "" || r.TargetAddr == "" {
		return errors.New("client_id, node_id, protocol, target_addr are required")
	}
	if p := strings.ToLower(r.Protocol); p != "tcp" && p != "udp" {
		return errors.New("protocol must be tcp or udp")
	}
	if r.ExternalPort < 0 || r.ExternalPort > 65535 {
		return errors.New("external_port must be 0 or between 1 and 65535")
	}
	return nil
}

func (r ACLRuleInfo) Validate() error {
	action := strings.ToLower(strings.TrimSpace(r.Action))
	if action != "allow" && action != "deny" {
		return errors.New("acl action must be allow or deny")
	}
	proto := strings.ToLower(strings.TrimSpace(r.Protocol))
	if proto != "" && proto != "any" && proto != "tcp" && proto != "udp" {
		return errors.New("acl protocol must be any, tcp, or udp")
	}
	cidr := strings.TrimSpace(r.CIDR)
	target := strings.TrimSpace(r.TargetPattern)
	if cidr == "" && target == "" {
		return errors.New("acl rule requires cidr or target_pattern")
	}
	if cidr != "" {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			if _, ipErr := netip.ParseAddr(cidr); ipErr != nil {
				return errors.New("acl cidr must be a valid IP or CIDR prefix")
			}
		}
	}
	return nil
}

func (r CreateOrderRequest) Validate() error {
	if strings.TrimSpace(r.PlanID) == "" {
		return errors.New("plan_id is required")
	}
	if p := strings.ToLower(strings.TrimSpace(r.Provider)); p != "" {
		switch p {
		case "mock", "stripe", "alipay", "wechat":
		default:
			return errors.New("provider must be mock, stripe, alipay, or wechat")
		}
	}
	return nil
}
