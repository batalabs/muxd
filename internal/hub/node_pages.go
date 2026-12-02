// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (h *Hub) handleWebNodes(w http.ResponseWriter, r *http.Request) {
	nodes := h.listNodes()
	var cards []nodeCard
	for _, n := range nodes {
		cards = append(cards, nodeCard{
			ID:       n.ID,
			Name:     n.Name,
			Status:   string(n.Status),
			Platform: n.Platform,
			Arch:     n.Arch,
			Version:  n.Version,
			Provider: n.Provider,
			Model:    n.Model,
			Tools:    len(n.Tools),
			MCP:      len(n.MCPTools),
		})
	}
	h.renderPage(w, r, "nodes", "Workers", &templateData{Nodes: cards})
}

func (h *Hub) handleWebNodeDetail(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	nodes := h.listNodes()
	var found *nodeDetailCard
	for _, n := range nodes {
		if n.ID == nodeID {
			found = &nodeDetailCard{
				ID:       n.ID,
				Name:     n.Name,
				Status:   string(n.Status),
				Platform: n.Platform,
				Arch:     n.Arch,
				Version:  n.Version,
				Provider: n.Provider,
				Model:    n.Model,
				Tools:    len(n.Tools),
				MCP:      len(n.MCPTools),
				LastSeen: nodeLastSeen(n.LastSeenAt),
			}
			break
		}
	}
	if found == nil {
		h.renderPage(w, r, "not_found", "Not Found", &templateData{})
		return
	}

	sessions := h.getAggregatedSessions(r)
	var nodeSess []sessionCard
	for _, s := range sessions {
		if strVal(s["node_id"]) != nodeID {
			continue
		}
		cost, _ := s["cost"].(float64)
		inTokens, _ := s["input_tokens"].(float64)
		outTokens, _ := s["output_tokens"].(float64)
		title := strVal(s["title"])
		if title == "" {
			if id := strVal(s["id"]); len(id) > 8 {
				title = id[:8]
			}
		}
		nodeSess = append(nodeSess, sessionCard{
			ID:       strVal(s["id"]),
			Title:    title,
			NodeID:   nodeID,
			NodeName: found.Name,
			Provider: strVal(s["provider"]),
			Model:    strVal(s["model"]),
			Cost:     cost,
			Tokens:   (inTokens + outTokens) / 1000,
			Messages: intVal(s["message_count"]),
			TimeAgo:  timeAgoStr(s["updated_at"]),
		})
	}

	h.renderPage(w, r, "node_detail", found.Name, &templateData{
		Node:             *found,
		Sessions2:        nodeSess,
		NodeConfigurable: h.nodeConfigOffered(),
	})
}

// nodeConfigOffered reports whether the dashboard may read and change a
// worker's config. Only the built-in local Hub may: its worker is the same
// person's. On a shared Hub every worker belongs to whoever enrolled it, and
// its keys and bind address are theirs to manage on that computer; the worker
// page still shows its model, provider and status from its heartbeats.
func (h *Hub) nodeConfigOffered() bool { return h.accounts == nil }

// handleWebNodeConfig fetches config from a daemon node via the hub proxy
// and renders it as an editable form.
func (h *Hub) handleWebNodeConfig(w http.ResponseWriter, r *http.Request) {
	if !h.nodeConfigOffered() {
		http.NotFound(w, r)
		return
	}
	nodeID := r.PathValue("id")
	node := h.getNode(nodeID)
	if node == nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "worker not found"})
		return
	}

	// Proxy GET /api/config to the daemon
	client := h.workerClient(10 * time.Second)
	url := node.origin() + "/api/config"
	req, err := http.NewRequestWithContext(r.Context(), "GET", url, nil)
	if err != nil {
		h.renderPage(w, r, "node_config", "Config Error", &templateData{NodeID: nodeID, NodeName: node.Name, Error: err.Error()})
		return
	}
	req.Header.Set("Authorization", "Bearer "+node.Token)
	resp, err := client.Do(req)
	if err != nil {
		h.renderPage(w, r, "node_config", "Config Error", &templateData{NodeID: nodeID, NodeName: node.Name, Error: fmt.Sprintf("Cannot reach worker: %v", err)})
		return
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != 200 {
		h.renderPage(w, r, "node_config", "Config Error", &templateData{NodeID: nodeID, NodeName: node.Name, Error: fmt.Sprintf("Worker returned status %d", resp.StatusCode)})
		return
	}

	// Parse into a generic map for template rendering
	var configMap map[string]any
	if err := json.Unmarshal(body, &configMap); err != nil {
		h.renderPage(w, r, "node_config", "Config Error", &templateData{NodeID: nodeID, NodeName: node.Name, Error: "Invalid config response"})
		return
	}

	h.renderPage(w, r, "node_config", node.Name+" Config", &templateData{
		NodeID:     nodeID,
		NodeName:   node.Name,
		NodeConfig: configMap,
		Saved:      r.URL.Query().Get("saved") == "1",
	})
}

// handleWebNodeConfigSave proxies config updates to a daemon node.
// The daemon's POST /api/config expects {"key": "dot.notation", "value": "..."},
// one key-value pair at a time. We send one request per changed field.
func (h *Hub) handleWebNodeConfigSave(w http.ResponseWriter, r *http.Request) {
	if !h.nodeConfigOffered() {
		http.NotFound(w, r)
		return
	}
	nodeID := r.PathValue("id")
	node := h.getNode(nodeID)
	if node == nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "worker not found"})
		return
	}

	// Map form field names to daemon config key format (dot notation).
	fieldToDaemonKey := map[string]string{
		"model":               "model",
		"zai_api_key":         "zai.api_key",
		"fireworks_api_key":   "fireworks.api_key",
		"anthropic_api_key":   "anthropic.api_key",
		"openai_api_key":      "openai.api_key",
		"google_api_key":      "google.api_key",
		"grok_api_key":        "grok.api_key",
		"mistral_api_key":     "mistral.api_key",
		"deepinfra_api_key":   "deepinfra.api_key",
		"brave_api_key":       "brave.api_key",
		"textbelt_api_key":    "textbelt.api_key",
		"daemon_bind_address": "daemon.bind_address",
		"ollama_url":          "ollama.url",
	}

	client := h.workerClient(10 * time.Second)
	daemonURL := node.origin() + "/api/config"

	for formField, daemonKey := range fieldToDaemonKey {
		val := r.FormValue(formField)
		if val == "" {
			continue
		}

		body, _ := json.Marshal(map[string]string{"key": daemonKey, "value": val})
		req, err := http.NewRequestWithContext(r.Context(), "POST", daemonURL, bytes.NewReader(body))
		if err != nil {
			h.renderPage(w, r, "node_config", "Config Error", &templateData{NodeID: nodeID, NodeName: node.Name, Error: err.Error()})
			return
		}
		req.Header.Set("Authorization", "Bearer "+node.Token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			h.renderPage(w, r, "node_config", "Config Error", &templateData{NodeID: nodeID, NodeName: node.Name, Error: fmt.Sprintf("Cannot reach worker: %v", err)})
			return
		}
		resp.Body.Close()

		if resp.StatusCode != 200 {
			h.renderPage(w, r, "node_config", "Config Error", &templateData{
				NodeID: nodeID, NodeName: node.Name,
				Error: fmt.Sprintf("Failed to set %s (HTTP %d)", daemonKey, resp.StatusCode),
			})
			return
		}
	}

	// Redirect back with success feedback
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/nodes/"+nodeID+"/config?saved=1")
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/nodes/"+nodeID+"/config?saved=1", http.StatusSeeOther)
}

func (h *Hub) handleWebNodeDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.deregisterNode(id); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not remove worker"})
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/nodes")
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/nodes", http.StatusSeeOther)
}

func (h *Hub) handleWebNodeRename(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	if err := h.renameNode(id, name); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not rename worker"})
		return
	}

	if r.Header.Get("Accept") == "application/json" {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/nodes/"+id)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/nodes/"+id, http.StatusSeeOther)
}

// nodeLastSeen is a worker's last contact for its page, or empty when the
// Hub has no record of one.
func nodeLastSeen(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}
