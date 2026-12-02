// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Hub dispatch limits. A dispatch acts for the member who owns the calling
// session, so the limits apply per member.
const (
	// dispatchTimeout bounds one remote turn, from session creation to the
	// last streamed event.
	dispatchTimeout = 10 * time.Minute
	// maxDispatchBody bounds the JSON request body.
	maxDispatchBody = 64 << 10
	// maxDispatchPrompt bounds the prompt handed to the target worker.
	maxDispatchPrompt = 32 << 10
	// maxDispatchOutput bounds the assistant text returned to the caller.
	maxDispatchOutput = 48 << 10
	// maxMemberDispatches bounds concurrent dispatches per member.
	maxMemberDispatches = 2
	// maxDispatchDepth is the deepest session that may dispatch. Sessions a
	// person starts have depth 0 and dispatched sessions have depth 1, so a
	// dispatched session cannot dispatch again.
	maxDispatchDepth = 0
)

// dispatchLimiter counts running dispatches per member. Its zero value is ready.
type dispatchLimiter struct {
	mu     sync.Mutex
	active map[string]int
}

func (l *dispatchLimiter) acquire(member string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		l.active = make(map[string]int)
	}
	if l.active[member] >= maxMemberDispatches {
		return false
	}
	l.active[member]++
	return true
}

func (l *dispatchLimiter) release(member string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[member] <= 1 {
		delete(l.active, member)
		return
	}
	l.active[member]--
}

// dispatchCaller is an authenticated worker acting for the member who owns
// one of its recorded sessions.
type dispatchCaller struct {
	worker  *Node
	session string
	owner   hubDevice
	origin  sessionOrigin
}

// authorizeDispatchCaller checks the worker's enrollment credential, that the
// Hub recorded sessionID for that worker, and that the session's owner is an
// active member who may still use the worker. It writes the refusal itself.
func (h *Hub) authorizeDispatchCaller(w http.ResponseWriter, r *http.Request, sessionID string) (dispatchCaller, bool) {
	device, err := authenticateHubDevice(r.Context(), h.db, accountBearer(r), workerDevice, time.Now())
	if errors.Is(err, errHubCredential) {
		http.Error(w, "Worker sign-in required", http.StatusUnauthorized)
		return dispatchCaller{}, false
	}
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return dispatchCaller{}, false
	}
	worker := h.getNode(device.workerID)
	if worker == nil || worker.Endpoint == "" {
		http.Error(w, "Worker is not registered with this Hub", http.StatusForbidden)
		return dispatchCaller{}, false
	}
	if !sessionIdentifier.MatchString(sessionID) {
		http.Error(w, "A session ID is required", http.StatusBadRequest)
		return dispatchCaller{}, false
	}
	caller := dispatchCaller{worker: worker, session: sessionID}
	err = h.db.QueryRowContext(r.Context(), `
 SELECT s.member_id, m.role, s.dispatch_depth, s.dispatched_from
 FROM hub_auth_sessions s JOIN hub_auth_members m ON m.id = s.member_id
 WHERE s.worker_id = ? AND s.id = ? AND m.revoked_at IS NULL`, device.workerID, sessionID).
		Scan(&caller.owner.memberID, &caller.owner.role, &caller.origin.depth, &caller.origin.from)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "This session was not started through the Hub, so it cannot use other workers", http.StatusForbidden)
		return dispatchCaller{}, false
	}
	if err != nil {
		http.Error(w, "Session access unavailable", http.StatusServiceUnavailable)
		return dispatchCaller{}, false
	}
	ok, err := permittedAccountWorker(r.Context(), h.db, caller.owner, device.workerID)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return dispatchCaller{}, false
	}
	if !ok {
		http.Error(w, "The session owner no longer has access to this worker", http.StatusForbidden)
		return dispatchCaller{}, false
	}
	return caller, true
}

// PeerWorker is a worker the session owner may hand work to.
type PeerWorker struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Version  string   `json:"version,omitempty"`
	Platform string   `json:"platform,omitempty"`
	Arch     string   `json:"arch,omitempty"`
	Model    string   `json:"model,omitempty"`
	Models   []string `json:"models"`
	Tools    []string `json:"tools,omitempty"`
	MCPTools []string `json:"mcp_tools,omitempty"`
}

// peerWorkers lists the workers granted to the caller's session owner, other
// than the caller itself.
func (h *Hub) peerWorkers(r *http.Request, caller dispatchCaller) ([]*Node, error) {
	nodes, err := h.accountWorkers(r.Context(), caller.owner)
	if err != nil {
		return nil, err
	}
	peers := nodes[:0]
	for _, node := range nodes {
		if node.ID != caller.worker.ID {
			peers = append(peers, node)
		}
	}
	return peers, nil
}

// workerPeers serves GET /api/worker/peers?session=<id>.
func (h *Hub) workerPeers(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	caller, ok := h.authorizeDispatchCaller(w, r, r.URL.Query().Get("session"))
	if !ok {
		return
	}
	nodes, err := h.peerWorkers(r, caller)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	peers := make([]PeerWorker, 0, len(nodes))
	for _, node := range nodes {
		online := node.Status == StatusOnline && node.Workspace != ""
		peer := PeerWorker{ID: node.ID, Name: node.Name, Status: string(StatusOffline), Version: node.Version,
			Platform: node.Platform, Arch: node.Arch, Model: node.Model, Models: []string{}, Tools: node.Tools, MCPTools: node.MCPTools}
		if online {
			peer.Status = string(StatusOnline)
			choices, err := h.accountModelChoices(r.Context(), node)
			if err != nil {
				http.Error(w, "Model list unavailable", http.StatusServiceUnavailable)
				return
			}
			for _, choice := range choices {
				if choice.Disabled == "" {
					peer.Models = append(peer.Models, choice.ID)
				}
			}
		}
		peers = append(peers, peer)
	}
	writeHubJSON(w, http.StatusOK, peers)
}

// resolvePeer finds the target by ID, or by a unique case-insensitive name,
// among the workers the session owner may use.
func resolvePeer(nodes []*Node, target string) (*Node, *sessionError) {
	for _, node := range nodes {
		if node.ID == target {
			return node, nil
		}
	}
	var named *Node
	for _, node := range nodes {
		if strings.EqualFold(node.Name, target) {
			if named != nil {
				return nil, &sessionError{http.StatusConflict, "More than one worker is named " + target + "; use the worker ID"}
			}
			named = node
		}
	}
	if named == nil {
		return nil, &sessionError{http.StatusNotFound, "No worker named " + target + " is available to the session owner"}
	}
	return named, nil
}
