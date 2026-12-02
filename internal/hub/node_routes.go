// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"regexp"
)

var nodeInstancePattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

type registerRequest struct {
	Name       string   `json:"name"`
	Host       string   `json:"host"`
	Port       int      `json:"port"`
	Token      string   `json:"token"`
	Version    string   `json:"version"`
	Platform   string   `json:"platform,omitempty"`
	Arch       string   `json:"arch,omitempty"`
	Provider   string   `json:"provider,omitempty"`
	Model      string   `json:"model,omitempty"`
	Tools      []string `json:"tools,omitempty"`
	MCPTools   []string `json:"mcp_tools,omitempty"`
	InstanceID string   `json:"instance_id,omitempty"`
	Workspace  string   `json:"workspace,omitempty"`
	Engines    []string `json:"engines,omitempty"`
}

func (h *Hub) handleRegisterNode(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if !decodeHubJSON(w, r, maxHubJSONBody, &req) {
		return
	}
	if req.Host == "" || req.Port == 0 || req.Token == "" {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "host, port, and token are required"})
		return
	}
	if req.InstanceID != "" && !nodeInstancePattern.MatchString(req.InstanceID) {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid node instance ID"})
		return
	}
	caps := NodeCapabilities{
		Platform:   req.Platform,
		Arch:       req.Arch,
		Provider:   req.Provider,
		Model:      req.Model,
		Tools:      req.Tools,
		MCPTools:   req.MCPTools,
		InstanceID: req.InstanceID,
		Engines:    req.Engines,
	}
	node, err := h.registerNode(req.Name, req.Host, req.Port, req.Token, req.Version, caps)
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeHubJSON(w, http.StatusCreated, map[string]string{"id": node.ID})
}

func (h *Hub) handleListNodes(w http.ResponseWriter, _ *http.Request) {
	nodes := h.listNodes()
	writeHubJSON(w, http.StatusOK, nodes)
}

func (h *Hub) handleGetNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	node := h.getNode(id)
	if node == nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	writeHubJSON(w, http.StatusOK, node)
}

func (h *Hub) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if h.getNode(id) == nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	// Parse optional capabilities update from heartbeat body.
	var caps NodeCapabilities
	if r.Body != nil && r.ContentLength > 0 {
		var hb heartbeatRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHubJSONBody)).Decode(&hb); err == nil {
			caps = NodeCapabilities(hb)
			caps.InstanceID = ""
		}
	}
	if err := h.touchNode(id, caps); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeHubJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Hub) handleNodeOffline(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.markNodeOffline(id); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not mark node offline"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type heartbeatRequest struct {
	Platform   string   `json:"platform,omitempty"`
	Arch       string   `json:"arch,omitempty"`
	Provider   string   `json:"provider,omitempty"`
	Model      string   `json:"model,omitempty"`
	Tools      []string `json:"tools,omitempty"`
	MCPTools   []string `json:"mcp_tools,omitempty"`
	InstanceID string   `json:"instance_id,omitempty"`
	Engines    []string `json:"engines,omitempty"`
}
