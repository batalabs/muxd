// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

func (h *Hub) handleWebWorkerCreate(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	if name == "" {
		data := h.workerListData()
		data.Error = "Agent name is required"
		h.renderPage(w, r, "workers", "Agents", data)
		return
	}

	id := generateWorkerID()
	if id == "" {
		h.logf("worker create: generateWorkerID returned empty")
		h.renderPage(w, r, "workers", "Agents", &templateData{Error: "Failed to generate agent ID"})
		return
	}
	worker := newWorkerFromForm(r, id, name)
	channelConfig, err := h.saveAgentChannelConfig(id, workerFormChannelConfig(r, ""), "")
	if err != nil {
		h.discardAgentSecrets(id)
		h.warnf("agent create: %v", err)
		data := h.workerListData()
		data.Error = "Could not save the agent's Slack tokens in the credential store"
		h.renderPage(w, r, "workers", "Agents", data)
		return
	}
	worker.ChannelConfig = channelConfig
	if err := h.createAgent(worker); err != nil {
		h.discardAgentSecrets(id)
		h.logf("worker create: store.CreateWorker failed: %v", err)
		h.renderPage(w, r, "workers", "Agents", &templateData{Error: fmt.Sprintf("Failed to create agent: %v", err)})
		return
	}
	h.refreshAgentChannel(id)

	// HX-Redirect makes htmx reload the full page so the new agent shows.
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/workers")
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/workers", http.StatusSeeOther)
}

// newWorkerFromForm builds a new agent from the create form, without its
// channel config, which holds secrets and is saved separately.
func newWorkerFromForm(r *http.Request, id, name string) *domain.Worker {
	role := r.FormValue("role")
	if role == "" {
		role = "agent"
	}
	reviewMode := r.FormValue("review_mode")
	if reviewMode == "" {
		reviewMode = "auto"
	}
	return &domain.Worker{
		ID:            id,
		Name:          name,
		Role:          role,
		Persona:       r.FormValue("persona"),
		ReviewMode:    reviewMode,
		Channels:      formListJSON(r.FormValue("channels")),
		ToolScope:     formListJSON(r.FormValue("allowed_tools")),
		Scope:         workerScopeJSON(r),
		Triggers:      "[]",
		Status:        "active",
		NodeID:        r.FormValue("node_id"),
		ChannelConfig: "{}",
	}
}

func (h *Hub) handleWebWorkerUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	worker, err := h.store.GetWorker(id)
	if err != nil {
		h.logf("worker update: GetWorker(%s) failed: %v", id, err)
		h.renderPage(w, r, "not_found", "Not Found", &templateData{})
		return
	}
	applyWorkerForm(r, worker)
	channelConfig, err := h.saveAgentChannelConfig(id, workerFormChannelConfig(r, worker.ChannelConfig), worker.ChannelConfig)
	if err != nil {
		h.warnf("agent update: %v", err)
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save the agent's Slack tokens"})
		return
	}
	worker.ChannelConfig = channelConfig
	if err := h.store.UpdateWorker(worker); err != nil {
		h.logf("worker update: UpdateWorker failed: %v", err)
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update worker"})
		return
	}
	h.refreshAgentChannel(id)
	http.Redirect(w, r, "/workers/"+id, http.StatusSeeOther)
}

// applyWorkerForm updates worker from the edit form. Blank text fields keep
// their saved values; the list and scope fields are replaced. The channel
// config is saved separately because it holds secrets.
func applyWorkerForm(r *http.Request, worker *domain.Worker) {
	if name := r.FormValue("name"); name != "" {
		worker.Name = strings.TrimSpace(name)
	}
	if role := r.FormValue("role"); role != "" {
		worker.Role = strings.TrimSpace(role)
	}
	if persona := r.FormValue("persona"); persona != "" {
		worker.Persona = persona
	}
	if reviewMode := r.FormValue("review_mode"); reviewMode != "" {
		worker.ReviewMode = reviewMode
	}
	if values := r.PostForm; values.Has("node_id") {
		worker.NodeID = values.Get("node_id")
	}
	worker.Channels = formListJSON(r.FormValue("channels"))
	worker.ToolScope = formListJSON(r.FormValue("allowed_tools"))
	worker.Scope = workerScopeJSON(r)
}
