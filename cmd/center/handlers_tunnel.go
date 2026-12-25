package main

import (
	"net/http"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/cache"
	"github.com/3130585774/netflow/pkg/proto"
)

func (a *app) apiRegisterNode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in proto.RegisterNodeRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.Validate(); err != nil {
		writeErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.Token != a.adminToken {
		writeErr(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	changed, err := a.store.UpsertNodeWithChange(r.Context(), in)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if a.cache != nil {
		err := a.cache.RecordHeartbeat(r.Context(), cache.NodeHeartbeat{
			NodeID:            in.NodeID,
			Addr:              in.Addr,
			RegionID:          in.RegionID,
			TenantID:          in.TenantID,
			Transport:         in.Transport,
			TransportAddrs:    in.TransportAddrs,
			ActiveConnections: in.ActiveConnections,
			LastSeenAt:        time.Now().UTC(),
		})
		a.metrics.RecordRedisOp("heartbeat", err)
	}
	// Only write an audit log when a node first registers or changes metadata,
	// preventing routine 10s heartbeats from flooding audit_logs.
	if changed {
		a.audit(r, proto.UserInfo{Username: in.NodeID, TenantID: in.TenantID}, "node.register", in.NodeID)
	}
	writeOK(w, proto.APIResponse{OK: true})
}

func (a *app) apiNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	nodes, err := a.store.ListNodesForUserWithCache(r.Context(), &u, a.cache)
	if err != nil {
		writeErr(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w, nodes)
}

func (a *app) apiNodeSubroute(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/nodes/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "events" && r.Method == http.MethodGet {
		a.apiNodeEvents(w, r, parts[0])
		return
	}
	if len(parts) == 2 && parts[1] == "tunnels" && r.Method == http.MethodGet {
		if !a.requireNode(w, r, parts[0]) {
			return
		}
		ts, err := a.store.ListTunnels(r.Context(), nil, parts[0])
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, ts)
		return
	}
	if len(parts) == 2 && parts[1] == "traffic" && r.Method == http.MethodPost {
		if !a.requireNode(w, r, parts[0]) {
			return
		}
		var reports []proto.TrafficReport
		if !decodeJSON(w, r, &reports) {
			return
		}
		if err := a.store.AddTraffic(r.Context(), reports); err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var rx, tx int64
		for _, rep := range reports {
			rx += rep.RxBytes
			tx += rep.TxBytes
		}
		a.metrics.RecordTraffic(rx, tx)
		if a.cache != nil {
			err := a.cache.RecordTraffic(r.Context(), parts[0], reports)
			a.metrics.RecordRedisOp("traffic", err)
		}
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiTunnels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		user, ok := a.userFromRequest(r)
		if !ok {
			writeErr(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var in proto.CreateTunnelRequest
		if !decodeJSON(w, r, &in) {
			return
		}
		if err := in.Validate(); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		t, err := a.store.CreateTunnelWithCache(r.Context(), user, in, a.cache)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, user, "tunnel.create", t.TunnelID)
		a.notifyNode(r.Context(), t.NodeID, "tunnel.create")
		writeOK(w, t)
	case http.MethodGet:
		nodeID := r.URL.Query().Get("node_id")
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		ts, err := a.store.ListTunnels(r.Context(), &u, nodeID)
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, ts)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiTunnelSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/tunnels/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "close" && r.Method == http.MethodPost {
		nodeID, _ := a.store.TunnelNodeID(r.Context(), parts[0])
		if err := a.store.CloseTunnelForUser(r.Context(), u, parts[0]); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "tunnel.close", parts[0])
		a.notifyNode(r.Context(), nodeID, "tunnel.close")
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}

func (a *app) apiACLRules(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		rules, err := a.store.ListACLRules(r.Context(), &u, r.URL.Query().Get("tunnel_id"))
		if err != nil {
			writeErr(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeOK(w, rules)
	case http.MethodPost:
		var in proto.ACLRuleInfo
		if !decodeJSON(w, r, &in) {
			return
		}
		in.Enabled = true
		rule, err := a.store.CreateACLRule(r.Context(), u, in)
		if err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "acl.create", rule.RuleID)
		targetNode := "*"
		if rule.TunnelID != "" {
			if nid, err := a.store.TunnelNodeID(r.Context(), rule.TunnelID); err == nil && nid != "" {
				targetNode = nid
			}
		}
		a.notifyNode(r.Context(), targetNode, "acl.create")
		writeOK(w, rule)
	default:
		writeErr(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) apiACLRuleSubroute(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/acl/rules/"), "/")
	if id != "" && !strings.Contains(id, "/") && r.Method == http.MethodDelete {
		if err := a.store.DeleteACLRule(r.Context(), u, id); err != nil {
			writeErr(w, err.Error(), http.StatusBadRequest)
			return
		}
		a.audit(r, u, "acl.delete", id)
		a.notifyNode(r.Context(), "*", "acl.delete")
		writeOK(w, proto.APIResponse{OK: true})
		return
	}
	writeErr(w, "not found", http.StatusNotFound)
}
