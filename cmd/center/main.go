package main

import (
	"encoding/json"
	"net/http"

	"github.com/3130585774/netflow/pkg/config"
	"github.com/3130585774/netflow/pkg/logx"
	"github.com/3130585774/netflow/pkg/proto"
	"github.com/3130585774/netflow/pkg/registry"
)

func main() {
	log := logx.New("[center]")
	addr := config.Env("CENTER_ADDR", ":18000")
	adminToken := config.Env("NETFLOW_ADMIN_TOKEN", "change-me")
	r := registry.NewMemory()

	http.HandleFunc("/v1/nodes/register", func(w http.ResponseWriter, req *http.Request) {
		var in proto.RegisterNodeRequest
		if req.Method != http.MethodPost {
			writeErr(w, "method not allowed", 405)
			return
		}
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			writeErr(w, "bad json", 400)
			return
		}
		if err := in.Validate(); err != nil {
			writeErr(w, err.Error(), 400)
			return
		}
		if in.Token != adminToken {
			writeErr(w, "unauthorized", 401)
			return
		}
		r.UpsertNode(proto.NodeInfo{NodeID: in.NodeID, Addr: in.Addr, Capabilities: []string{"tcp"}})
		writeOK(w, proto.APIResponse{OK: true})
	})

	http.HandleFunc("/v1/tunnels", func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case http.MethodPost:
			var in proto.CreateTunnelRequest
			if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
				writeErr(w, "bad json", 400)
				return
			}
			if err := in.Validate(); err != nil {
				writeErr(w, err.Error(), 400)
				return
			}
			t, err := r.CreateTunnel(proto.TunnelInfo{ClientID: in.ClientID, NodeID: in.NodeID, Protocol: in.Protocol, TargetAddr: in.TargetAddr, ExternalPort: in.ExternalPort})
			if err != nil {
				writeErr(w, err.Error(), 400)
				return
			}
			writeOK(w, t)
		case http.MethodGet:
			nodeID := req.URL.Query().Get("node_id")
			if nodeID != "" {
				writeOK(w, r.ListTunnelsByNode(nodeID))
				return
			}
			writeOK(w, r.ListTunnels())
		default:
			writeErr(w, "method not allowed", 405)
		}
	})

	http.HandleFunc("/v1/nodes", func(w http.ResponseWriter, req *http.Request) { writeOK(w, r.ListNodes()) })
	log.Printf("center listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}

func writeOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func writeErr(w http.ResponseWriter, msg string, code int) {
	w.WriteHeader(code)
	writeOK(w, proto.APIResponse{OK: false, Error: msg})
}
