// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (h *Hub) handleWebWorkers(w http.ResponseWriter, r *http.Request) {
	h.renderPage(w, r, "workers", "Agents", h.workerListData())
}

func (h *Hub) handleWebWorkerDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteWorker(id); err != nil {
		h.logf("worker delete: %v", err)
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not remove worker"})
		return
	}
	h.forgetAgent(id)
	h.handleWebWorkers(w, r)
}

func (h *Hub) handleWebWorkerDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wk, err := h.store.GetWorker(id)
	if err != nil {
		h.renderPage(w, r, "not_found", "Not Found", &templateData{})
		return
	}
	var channels []string
	_ = json.Unmarshal([]byte(wk.Channels), &channels)

	// Resolve node name
	nodeLookup := map[string]string{}
	for _, n := range h.listNodes() {
		nodeLookup[n.ID] = n.Name
	}

	data := &templateData{
		Worker: workerDetailCard{
			ID:         wk.ID,
			Name:       wk.Name,
			Role:       wk.Role,
			Status:     wk.Status,
			Channels:   strings.Join(channels, ", "),
			ReviewMode: wk.ReviewMode,
			Persona:    wk.Persona,
			CreatedAt:  wk.CreatedAt.Format(time.RFC3339),
			NodeID:     wk.NodeID,
			NodeName:   nodeLookup[wk.NodeID],
		},
	}

	cc, _ := parseChannelConfig(wk.ChannelConfig)
	data.SlackChannel = cc.setting("slack", "channel")
	data.SlackBotToken = secretStatus(cc, slackBotToken)
	data.SlackAppToken = secretStatus(cc, slackAppToken)
	data.WebhookSecret = agentSecretStatus(wk)[webhookSecretField.name()]

	// Parse scope/guardrails for display
	var tools []string
	_ = json.Unmarshal([]byte(wk.ToolScope), &tools)
	if len(tools) > 0 {
		data.WorkerTools = strings.Join(tools, ", ")
	}
	var scope WorkerScope
	if json.Unmarshal([]byte(wk.Scope), &scope) == nil {
		data.WorkerMaxTokens = scope.MaxTokensPerTurn
		data.WorkerMaxCost = scope.MaxCostPerDay
		data.WorkerMaxIters = scope.MaxIterations
		if len(scope.Repos) > 0 {
			data.WorkerRepos = strings.Join(scope.Repos, ", ")
		}
	}

	// Pre-populate edit form fields
	data.EditWorker = true
	data.EditNodeID = wk.NodeID
	var editTools []string
	_ = json.Unmarshal([]byte(wk.ToolScope), &editTools)
	data.EditAllowedTools = strings.Join(editTools, ", ")
	data.EditMaxTokens = scope.MaxTokensPerTurn
	data.EditMaxCost = scope.MaxCostPerDay
	data.EditMaxIters = scope.MaxIterations
	data.EditAllowedRepos = strings.Join(scope.Repos, ", ")

	data.EditSlackChannel = data.SlackChannel

	// Nodes for the edit form selector
	var editNodes []nodeCard
	for _, n := range h.listNodes() {
		if n.Status == StatusOnline {
			editNodes = append(editNodes, nodeCard{
				ID:       n.ID,
				Name:     n.Name,
				Status:   string(n.Status),
				Platform: n.Platform,
			})
		}
	}
	data.WorkerNodes = editNodes

	h.renderPage(w, r, "worker_detail", wk.Name, data)
}

func generateWorkerID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
