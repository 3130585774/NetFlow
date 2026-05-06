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
	CenterURL    string
	NodeID       string
	NodeAddr     string
	PublicDomain string
	RegionID     string
	Token        string
	PortStart    int
	PortEnd      int
	Client       *http.Client
	Interval     time.Duration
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
	req := proto.RegisterNodeRequest{NodeID: a.NodeID, Addr: a.NodeAddr, PublicDomain: a.PublicDomain, RegionID: a.RegionID, Token: a.Token, PortStart: a.PortStart, PortEnd: a.PortEnd, Capabilities: []string{"tcp", "udp"}}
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
