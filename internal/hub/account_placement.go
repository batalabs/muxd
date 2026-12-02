// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/url"
)

type placementWorker struct {
	ID, Name, Workspace string
	Online              bool
}

// accountPlacementPage is the data of Your sessions. Sessions lists the
// member's own sessions on every worker they can use; Models holds the model
// choices of each online worker for the New session form.
type accountPlacementPage struct {
	Page, Version, Origin string
	// WorkerID is the worker the plain page's create form uses.
	WorkerID string
	// Created is the id of a session just created on WorkerID.
	Created  string
	Workers  []placementWorker
	Models   map[string][]AccountModel
	Sessions []accountSessionRow
}

func (h *Hub) accountSessionsPage(w http.ResponseWriter, r *http.Request, member hubDevice) {
	nodes, err := h.accountWorkers(r.Context(), member)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	models, err := h.sessionModels(r.Context())
	if err != nil {
		http.Error(w, "Model list unavailable", http.StatusServiceUnavailable)
		return
	}
	placement := &accountPlacementPage{Page: "account_sessions", Version: h.version, Origin: h.accounts.origin,
		WorkerID: r.URL.Query().Get("worker"), Workers: make([]placementWorker, 0, len(nodes)),
		Models: make(map[string][]AccountModel)}
	if placement.WorkerID == "" {
		// Open on the first worker, preferring one that is online, so the
		// member can start a session without picking a worker first.
		placement.WorkerID = defaultPlacementWorker(nodes)
	}
	for _, node := range nodes {
		online := placementOnline(node)
		placement.Workers = append(placement.Workers, placementWorker{node.ID, node.Name, node.Workspace, online})
		if !online {
			continue
		}
		choices, err := h.accountModelChoices(r.Context(), node)
		if err != nil {
			http.Error(w, "Worker models unavailable", http.StatusServiceUnavailable)
			return
		}
		placement.Models[node.ID] = choices
	}
	placement.Sessions, err = h.listAccountSessions(r.Context(), member.memberID, nodes, models)
	if err != nil {
		http.Error(w, "Session list unavailable", http.StatusServiceUnavailable)
		return
	}
	created := r.URL.Query().Get("session")
	for _, session := range placement.Sessions {
		if session.ID == created && session.WorkerID == placement.WorkerID {
			placement.Created = created
			break
		}
	}
	h.renderPage(w, r, "account_sessions", "Your sessions", &templateData{Placement: placement, MemberMode: !canAdminister(member.role)})
}

func (h *Hub) startAccountBrowserSession(w http.ResponseWriter, r *http.Request, member hubDevice) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil || r.PostForm.Get("model") == "" || r.PostForm.Get("worker") == "" {
		http.Error(w, "Choose a worker and model", http.StatusBadRequest)
		return
	}
	workerID := r.PostForm.Get("worker")
	r.SetPathValue("nodeID", workerID)
	if id := h.createPinnedSession(w, r, member, r.PostForm.Get("model")); id != "" {
		params := url.Values{"worker": {workerID}, "session": {id}}
		http.Redirect(w, r, "/access/sessions?"+params.Encode(), http.StatusSeeOther)
	}
}

// defaultPlacementWorker picks the worker the plain page's create form opens
// on: the first online one, else the first one, else none.
func defaultPlacementWorker(nodes []*Node) string {
	for _, node := range nodes {
		if placementOnline(node) {
			return node.ID
		}
	}
	if len(nodes) > 0 {
		return nodes[0].ID
	}
	return ""
}
