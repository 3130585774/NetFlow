package proto

import (
	"errors"
	"strings"
)

func (r RegisterNodeRequest) Validate() error {
	if r.NodeID == "" || r.Addr == "" || r.Token == "" {
		return errors.New("node_id, addr and token are required")
	}
	if (r.PortStart == 0) != (r.PortEnd == 0) || r.PortStart < 0 || r.PortEnd < 0 || (r.PortStart > 0 && r.PortStart > r.PortEnd) {
		return errors.New("invalid node port range")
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
