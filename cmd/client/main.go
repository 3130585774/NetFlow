package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

type probedNode struct {
	Node    proto.NodeInfo
	Latency time.Duration
	Err     error
}

func main() {
	center := flag.String("center", "http://127.0.0.1:18000", "center api")
	mode := flag.String("mode", "discover", "discover|create")
	clientID := flag.String("client-id", "client-1", "client id")
	nodeID := flag.String("node-id", "", "target node (optional in create; auto-select if empty)")
	protocol := flag.String("protocol", "tcp", "transport protocol")
	target := flag.String("target", "127.0.0.1:8080", "private service")
	extPort := flag.Int("external-port", 0, "external port on node (0 = auto allocate)")
	flag.Parse()

	nodes, err := fetchNodes(*center)
	if err != nil {
		panic(err)
	}
	probed := probeNodes(nodes)
	printNodes(probed)
	if *mode == "discover" {
		return
	}

	if *nodeID == "" {
		best := selectBestNode(probed)
		if best == nil {
			fmt.Fprintln(os.Stderr, "no reachable node")
			os.Exit(1)
		}
		*nodeID = best.Node.NodeID
		fmt.Printf("auto-selected node: %s latency=%s\n", best.Node.NodeID, best.Latency)
	}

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
	var out proto.TunnelInfo
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		panic(err)
	}
	fmt.Printf("tunnel created: node=%s public=%s:%d target=%s\n", out.NodeID, nodeAddrByID(nodes, out.NodeID), out.ExternalPort, out.TargetAddr)
}

func fetchNodes(center string) ([]proto.NodeInfo, error) {
	resp, err := http.Get(center + "/v1/nodes")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var nodes []proto.NodeInfo
	return nodes, json.NewDecoder(resp.Body).Decode(&nodes)
}
func probeNodes(nodes []proto.NodeInfo) []probedNode {
	out := make([]probedNode, 0, len(nodes))
	for _, n := range nodes {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", n.Addr, 1200*time.Millisecond)
		lat := time.Since(start)
		if conn != nil {
			conn.Close()
		}
		out = append(out, probedNode{Node: n, Latency: lat, Err: err})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Latency < out[j].Latency })
	return out
}
func selectBestNode(in []probedNode) *probedNode {
	for i := range in {
		if in[i].Err == nil {
			return &in[i]
		}
	}
	return nil
}
func printNodes(in []probedNode) {
	fmt.Println("available nodes:")
	for _, n := range in {
		if n.Err != nil {
			fmt.Printf("- %s (%s): unreachable (%v)\n", n.Node.NodeID, n.Node.Addr, n.Err)
			continue
		}
		fmt.Printf("- %s (%s): %s\n", n.Node.NodeID, n.Node.Addr, n.Latency)
	}
}
func nodeAddrByID(nodes []proto.NodeInfo, id string) string {
	for _, n := range nodes {
		if n.NodeID == id {
			return n.Addr
		}
	}
	return "unknown"
}
