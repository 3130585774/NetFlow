package nodeagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

type Agent struct {
	CenterURL      string
	NodeID         string
	NodeAddr       string
	PublicDomain   string
	RegionID       string
	TenantID       string
	Token          string
	PortStart      int
	PortEnd        int
	Transport      string
	TransportAddrs map[string]string
	Capabilities   []string
	ActiveConns    func() int
	Client         *http.Client
	Interval       time.Duration
}

func (a *Agent) Run(ctx context.Context) error {
	if a.Client == nil {
		a.Client = &http.Client{Timeout: 5 * time.Second}
	}
	if a.Interval <= 0 {
		a.Interval = 10 * time.Second
	}

	if err := a.register(); err != nil {
		return err
	}
	ticker := time.NewTicker(a.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			_ = a.register() // best-effort heartbeat/re-register
		}
	}
}

func (a *Agent) register() error {
	caps := a.Capabilities
	if len(caps) == 0 {
		caps = []string{"tcp", "udp"}
	}
	active := 0
	if a.ActiveConns != nil {
		active = a.ActiveConns()
	}
	req := proto.RegisterNodeRequest{
		NodeID:            a.NodeID,
		Addr:              a.NodeAddr,
		PublicDomain:      a.PublicDomain,
		RegionID:          a.RegionID,
		TenantID:          a.TenantID,
		Token:             a.Token,
		PortStart:         a.PortStart,
		PortEnd:           a.PortEnd,
		Capabilities:      caps,
		Transport:         a.Transport,
		TransportAddrs:    a.TransportAddrs,
		ActiveConnections: active,
	}
	if err := req.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(req)
	resp, err := a.Client.Post(a.CenterURL+"/v1/nodes/register", "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("register failed: status %d", resp.StatusCode)
	}
	return nil
}
