package proto

import "errors"

func (r RegisterNodeRequest) Validate() error {
	if r.NodeID == "" || r.Addr == "" || r.Token == "" {
		return errors.New("node_id, addr and token are required")
	}
	return nil
}

func (r CreateTunnelRequest) Validate() error {
	if r.ClientID == "" || r.NodeID == "" || r.Protocol == "" || r.TargetAddr == "" {
		return errors.New("client_id, node_id, protocol, target_addr are required")
	}
	if r.ExternalPort < 0 || r.ExternalPort > 65535 {
		return errors.New("external_port must be 0 or between 1 and 65535")
	}
	return nil
}
