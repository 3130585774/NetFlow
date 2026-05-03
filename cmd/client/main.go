package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/3130585774/netflow/pkg/proto"
)

func main() {
	center := flag.String("center", "http://127.0.0.1:18000", "center api")
	clientID := flag.String("client-id", "client-1", "client id")
	nodeID := flag.String("node-id", "node-1", "target node")
	protocol := flag.String("protocol", "tcp", "transport protocol")
	target := flag.String("target", "127.0.0.1:8080", "private service")
	extPort := flag.Int("external-port", 19000, "external port record")
	flag.Parse()

	req := proto.CreateTunnelRequest{ClientID: *clientID, NodeID: *nodeID, Protocol: *protocol, TargetAddr: *target, ExternalPort: *extPort}
	if err := req.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	body, _ := json.Marshal(req)
	resp, err := http.Post(*center+"/v1/tunnels", "application/json", bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	fmt.Printf("status=%d tunnel response: %+v\n", resp.StatusCode, out)
	if resp.StatusCode >= 300 {
		os.Exit(1)
	}
}
