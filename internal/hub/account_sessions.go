// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

var sessionIdentifier = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var sessionPrefix = regexp.MustCompile("^[a-f0-9-]{8,35}$")
var submissionIdentifier = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

func (h *Hub) withAccountCLI(next func(http.ResponseWriter, *http.Request, hubDevice)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.accountRoute(w, r) {
			return
		}
		device, err := authenticateHubDevice(r.Context(), h.db, accountBearer(r), cliDevice, time.Now())
		if errors.Is(err, errHubCredential) {
			http.Error(w, "Sign in to this Hub first", http.StatusUnauthorized)
			return
		}
		if err != nil {
			http.Error(w, "Hub sign-in unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := renewHubDevice(r.Context(), h.db, device, time.Now()); err != nil {
			http.Error(w, "Hub sign-in unavailable", http.StatusServiceUnavailable)
			return
		}
		next(w, r, device)
	}
}

func permittedAccountWorker(ctx context.Context, db *sql.DB, member hubDevice, workerID string) (bool, error) {
	var matched int
	err := db.QueryRowContext(ctx, `
 SELECT count(*) FROM hub_auth_workers w WHERE w.id = ? AND w.endpoint <> ''
 AND EXISTS (SELECT 1 FROM hub_auth_devices d
   WHERE d.worker_id = w.id AND d.kind = 'worker' AND d.revoked_at IS NULL AND d.expires_at > ?)
 AND (? IN `+administratorRolesSQL+` OR EXISTS (SELECT 1 FROM hub_auth_worker_grants g WHERE g.worker_id = w.id AND g.member_id = ?))
 `, workerID, time.Now().UnixMilli(), member.role, member.memberID).Scan(&matched)
	return matched == 1, err
}

func (h *Hub) accountWorker(w http.ResponseWriter, r *http.Request, member hubDevice) *Node {
	id := r.PathValue("nodeID")
	ok, err := permittedAccountWorker(r.Context(), h.db, member, id)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return nil
	}
	if !ok {
		http.NotFound(w, r)
		return nil
	}
	node := h.getNode(id)
	if node == nil || node.Status != StatusOnline || node.Endpoint == "" || node.Workspace == "" {
		http.Error(w, "Worker is offline or has not reported a workspace", http.StatusServiceUnavailable)
		return nil
	}
	return node
}

func (h *Hub) accountListWorkers(w http.ResponseWriter, r *http.Request, member hubDevice) {
	nodes, err := h.accountWorkers(r.Context(), member)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	writeHubJSON(w, http.StatusOK, nodes)
}

func (h *Hub) accountWorkers(ctx context.Context, member hubDevice) ([]*Node, error) {
	nodes := make([]*Node, 0)
	for _, node := range h.listNodes() {
		ok, err := permittedAccountWorker(ctx, h.db, member, node.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			nodes = append(nodes, node)
		}
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Status != nodes[j].Status {
			return nodes[i].Status == StatusOnline
		}
		if nodes[i].Name != nodes[j].Name {
			return nodes[i].Name < nodes[j].Name
		}
		return nodes[i].ID < nodes[j].ID
	})
	return nodes, nil
}

func (h *Hub) accountCreateSession(w http.ResponseWriter, r *http.Request, member hubDevice) {
	var input struct {
		ModelID string `json:"model_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&input); err != nil {
		http.Error(w, "Invalid session request", http.StatusBadRequest)
		return
	}
	if id := h.createPinnedSession(w, r, member, input.ModelID); id != "" {
		writeHubJSON(w, http.StatusOK, map[string]string{"session_id": id})
	}
}

func (h *Hub) accountWorkerRequest(ctx context.Context, node *Node, method, path string, body []byte) (*http.Response, error) {
	target, err := h.workerTarget(node)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(target.String(), "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+node.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return h.workerClient(10 * time.Second).Do(req)
}

func (h *Hub) accountListSessions(w http.ResponseWriter, r *http.Request, member hubDevice) {
	nodeID := r.PathValue("nodeID")
	ok, err := permittedAccountWorker(r.Context(), h.db, member, nodeID)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > 200 {
		limit = 200
	}
	output, err := h.listPinnedSessions(r.Context(), nodeID, member.memberID, limit)
	if err != nil {
		http.Error(w, "Session list unavailable", http.StatusServiceUnavailable)
		return
	}
	writeHubJSON(w, http.StatusOK, output)
}

func (h *Hub) listPinnedSessions(ctx context.Context, nodeID, memberID string, limit int) ([]domain.Session, error) {
	rows, err := h.db.QueryContext(ctx, `
 SELECT id,workspace,model,title,created_at,updated_at FROM hub_auth_sessions
 WHERE member_id = ? AND worker_id = ? ORDER BY updated_at DESC,id LIMIT ?`,
		memberID, nodeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := make([]domain.Session, 0)
	for rows.Next() {
		var sess domain.Session
		var created, updated int64
		if err := rows.Scan(&sess.ID, &sess.ProjectPath, &sess.Model, &sess.Title, &created, &updated); err != nil {
			return nil, err
		}
		sess.CreatedAt, sess.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
		output = append(output, sess)
	}
	return output, rows.Err()
}

func (h *Hub) accountSessionRequest(w http.ResponseWriter, r *http.Request, member hubDevice) {
	id := r.PathValue("id")
	action := r.PathValue("action")
	exact := sessionIdentifier.MatchString(id)
	prefix := r.Method == http.MethodGet && action == "" && sessionPrefix.MatchString(id)
	if (!exact && !prefix) || !accountSessionOperation(r.Method, action) {
		http.NotFound(w, r)
		return
	}
	node := h.accountWorker(w, r, member)
	if node == nil {
		return
	}
	var workspace, model string
	var err error
	if exact {
		err = h.db.QueryRowContext(r.Context(), `SELECT workspace,model FROM hub_auth_sessions
 WHERE worker_id=? AND id=? AND member_id=?`, node.ID, id, member.memberID).Scan(&workspace, &model)
	} else {
		err = h.db.QueryRowContext(r.Context(), `SELECT min(id),min(workspace),min(model) FROM hub_auth_sessions
 WHERE worker_id=? AND member_id=? AND id LIKE ? HAVING count(*)=1`,
			node.ID, member.memberID, id+"%").Scan(&id, &workspace, &model)
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Session access unavailable", http.StatusServiceUnavailable)
		return
	}
	modelID, hosted := provider.HostedModelID(model)
	if workspace != node.Workspace || (!hosted && model != node.Model) || (hosted && !slices.Contains(node.Engines, hostedEngine)) {
		http.Error(w, "Session worker workspace or model has changed", http.StatusConflict)
		return
	}
	path := "/api/sessions/" + id
	if action != "" {
		path += "/" + action
	}
	if hosted && action == "suggest" {
		// Hosted inference is granted per submitted turn; follow-up
		// suggestions would spend the Hub's quota, so they are not offered.
		http.Error(w, "Suggestions are not available for hosted models", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPost && (action == "title" || action == "branch") {
		h.accountSessionMetadataWrite(w, r, node, member, id, model, action, path)
		return
	}
	target, err := h.workerTarget(node)
	if err != nil {
		http.Error(w, "Invalid worker endpoint", http.StatusBadGateway)
		return
	}
	if r.Method == http.MethodPost && !bufferProxiedBody(w, r, maxProxiedSubmitBody) {
		return
	}
	if r.Method == http.MethodPost && action == "permissions" && !allowSessionPermissions(w, r, member) {
		return
	}
	var grant string
	if hosted && action == "submit" && r.Method == http.MethodPost {
		grant, err = h.issueHostedExecution(r.Context(), node.ID, id, modelID)
		if err != nil {
			http.Error(w, "Could not authorize hosted inference", http.StatusServiceUnavailable)
			return
		}
	}
	proxy := &httputil.ReverseProxy{
		Transport: h.workerTransport(),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.URL.Path = target.Scheme, target.Host, path
			p.Out.URL.RawPath, p.Out.URL.RawQuery, p.Out.Host = "", "", target.Host
			p.Out.URL.ForceQuery = false
			p.Out.Header = make(http.Header)
			for _, header := range []string{"Accept", "Content-Type", "Idempotency-Key", "Last-Event-ID"} {
				if value := p.In.Header.Get(header); value != "" {
					p.Out.Header.Set(header, value)
				}
			}
			p.Out.Header.Set("Authorization", "Bearer "+node.Token)
			if grant != "" {
				p.Out.Header.Set(provider.HostedGrantHeader, grant)
			}
		},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del("Set-Cookie")
			response.Header.Del("Location")
			response.Header.Del(provider.HostedGrantHeader)
			if response.StatusCode >= 300 && response.StatusCode < 400 {
				return errors.New("unexpected redirect from worker")
			}
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				var err error
				if r.Method == http.MethodDelete {
					_, err = h.db.ExecContext(r.Context(), "DELETE FROM hub_auth_sessions WHERE worker_id=? AND id=? AND member_id=?", node.ID, id, member.memberID)
				} else if r.Method == http.MethodPost {
					_, err = h.db.ExecContext(r.Context(), "UPDATE hub_auth_sessions SET updated_at=? WHERE worker_id=? AND id=? AND member_id=?", time.Now().UnixMilli(), node.ID, id, member.memberID)
				}
				if err != nil {
					// The worker already applied the request; only the Hub's record is stale.
					h.logf("updating session record %s on worker %s: %v", id, node.ID, err)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "Worker request failed", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func accountSessionOperation(method, action string) bool {
	switch method {
	case http.MethodGet:
		switch action {
		case "", "messages", "events", "status":
			return true
		}
		key, ok := strings.CutPrefix(action, "submissions/")
		return ok && submissionIdentifier.MatchString(key)
	case http.MethodPost:
		switch action {
		case "submit", "cancel", "ask-response", "undo", "redo", "title", "branch", "suggest", "permissions":
			return true
		}
	case http.MethodDelete:
		return action == ""
	}
	return false
}

func (h *Hub) accountSessionMetadataWrite(w http.ResponseWriter, r *http.Request, node *Node, member hubDevice, id, model, action, path string) {
	var input struct {
		Title      string `json:"title,omitempty"`
		AtSequence int    `json:"at_sequence,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&input); err != nil ||
		(action == "title" && (strings.TrimSpace(input.Title) == "" || len(input.Title) > 512)) ||
		(action == "branch" && input.AtSequence < 0) {
		http.Error(w, "Invalid session update", http.StatusBadRequest)
		return
	}
	payload, _ := json.Marshal(input)
	resp, err := h.accountWorkerRequest(r.Context(), node, http.MethodPost, path, payload)
	if err != nil {
		http.Error(w, "Worker could not update session", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "Worker rejected session update", http.StatusBadGateway)
		return
	}
	if action == "title" {
		_, err = h.db.ExecContext(r.Context(), "UPDATE hub_auth_sessions SET title=?,updated_at=? WHERE worker_id=? AND id=? AND member_id=?",
			input.Title, time.Now().UnixMilli(), node.ID, id, member.memberID)
		if err != nil {
			http.Error(w, "Could not save session title", http.StatusServiceUnavailable)
			return
		}
		writeHubJSON(w, http.StatusOK, map[string]string{"title": input.Title})
		return
	}
	var branch domain.Session
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&branch); err != nil ||
		!sessionIdentifier.MatchString(branch.ID) || branch.ProjectPath != node.Workspace {
		http.Error(w, "Worker returned an invalid branch", http.StatusBadGateway)
		return
	}
	origin, err := h.recordedSessionOrigin(r.Context(), node.ID, id)
	if err != nil {
		http.Error(w, "Could not record branch ownership", http.StatusServiceUnavailable)
		return
	}
	origin.title = ""
	if err := h.recordAccountSession(r.Context(), node, member, branch.ID, model, origin); err != nil {
		http.Error(w, "Could not record branch ownership", http.StatusServiceUnavailable)
		return
	}
	writeHubJSON(w, http.StatusOK, branch)
}

// maxProxiedSubmitBody caps a request body the Hub forwards to a worker, such
// as a submitted message. It matches the worker's own cap.
const maxProxiedSubmitBody = 20 << 20

// msgSubmitTooLarge is the Hub's answer to an oversized proxied request.
const msgSubmitTooLarge = "Message too large for the Hub (limit 20 MiB)"

// bufferProxiedBody reads the whole request body, up to limit bytes, so an
// oversized one is refused with 413 before anything reaches the worker.
func bufferProxiedBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		http.Error(w, msgSubmitTooLarge, http.StatusRequestEntityTooLarge)
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, msgSubmitTooLarge, http.StatusRequestEntityTooLarge)
		return false
	}
	if err != nil {
		http.Error(w, "Could not read the request", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return true
}
