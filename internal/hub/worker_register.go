// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// registerEnrolledWorker records where an enrolled worker can be reached:
// its owner-approved HTTPS endpoint, or loopback for the worker this Hub runs
// in its own process.
func (h *Hub) registerEnrolledWorker(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var req registerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || req.Token == "" || len(req.Token) > 256 || len(req.Workspace) > 4096 {
		http.Error(w, "Invalid worker registration", http.StatusBadRequest)
		return
	}
	h.scopedWorkerOperation(w, r, func(device hubDevice) {
		var name, endpoint string
		var local bool
		if err := h.db.QueryRowContext(r.Context(), "SELECT name,endpoint,local FROM hub_auth_workers WHERE id = ?", device.workerID).Scan(&name, &endpoint, &local); err != nil {
			http.Error(w, "Worker identity unavailable", http.StatusServiceUnavailable)
			return
		}
		if local {
			// The same-machine worker is reached on loopback at the port it
			// reports, and only when it registers from this computer.
			if !fromLocalWorkerListener(r) {
				http.Error(w, "This worker registers only from the Hub's own computer", http.StatusForbidden)
				return
			}
			loopback, err := localEndpoint(req.Port)
			if err == nil {
				_, err = h.db.ExecContext(r.Context(), "UPDATE hub_auth_workers SET endpoint = ? WHERE id = ?", loopback, device.workerID)
			}
			if err == nil {
				_, err = h.db.ExecContext(r.Context(), "DELETE FROM nodes WHERE id = ? AND endpoint <> ?", device.workerID, loopback)
			}
			if err != nil {
				http.Error(w, "Invalid worker registration", http.StatusBadRequest)
				return
			}
			endpoint = loopback
		}
		origin, err := url.Parse(endpoint)
		if err != nil || (!local && origin.Scheme != "https") {
			http.Error(w, "Worker has no approved HTTPS endpoint", http.StatusConflict)
			return
		}
		port := 443
		if origin.Port() != "" {
			port, err = strconv.Atoi(origin.Port())
			if err != nil || port < 1 || port > 65535 {
				http.Error(w, "Invalid worker endpoint", http.StatusConflict)
				return
			}
		}
		now := time.Now().UTC()
		node := Node{ID: device.workerID, InstanceID: device.workerID, Name: name, Host: origin.Hostname(), Port: port,
			Endpoint: endpoint, Token: req.Token, Version: req.Version, Status: StatusOnline, RegisteredAt: now, LastSeenAt: now,
			Workspace: req.Workspace}
		NodeCapabilities{Platform: req.Platform, Arch: req.Arch, Provider: req.Provider, Model: req.Model,
			Engines: req.Engines, Tools: req.Tools, MCPTools: req.MCPTools}.applyTo(&node)
		engines, _ := json.Marshal(node.Engines)
		result, err := h.db.ExecContext(r.Context(), `
  INSERT INTO nodes (id, name,host,port,token,version,status,registered_at,last_seen_at,instance_id,engines_json,endpoint,workspace)
  VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
  ON CONFLICT(id) DO UPDATE SET token=excluded.token,version=excluded.version,status=excluded.status,
  last_seen_at=excluded.last_seen_at,engines_json=excluded.engines_json,workspace=excluded.workspace
  WHERE nodes.endpoint=excluded.endpoint AND nodes.instance_id=excluded.instance_id`, node.ID, node.Name, node.Host, node.Port, node.Token, node.Version,
			node.Status, now.Format(time.RFC3339), now.Format(time.RFC3339), node.InstanceID, string(engines), node.Endpoint, node.Workspace)
		if err != nil {
			http.Error(w, "Could not register worker", http.StatusServiceUnavailable)
			return
		}
		rows, err := result.RowsAffected()
		if err != nil || rows != 1 {
			http.Error(w, "Worker ID conflicts with an existing worker", http.StatusConflict)
			return
		}
		h.mu.Lock()
		if previous := h.nodes[node.ID]; previous != nil {
			node.RegisteredAt = previous.RegisteredAt
		}
		h.nodes[node.ID] = &node
		h.mu.Unlock()
		writeHubJSON(w, http.StatusCreated, map[string]string{"id": node.ID})
	})
}
