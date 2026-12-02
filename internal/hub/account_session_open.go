// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

// sessionOrigin records how a session came to exist. A person's session has
// depth 0; a session created by hub_dispatch has its parent's depth plus one
// and names the worker that dispatched it.
type sessionOrigin struct {
	depth int
	from  string
	title string
}

// sessionError is a refusal with the HTTP status and message to show.
type sessionError struct {
	status  int
	message string
}

func (e *sessionError) Error() string { return e.message }

// writeSessionError writes a sessionError as-is and any other error as 503.
func writeSessionError(w http.ResponseWriter, err error) {
	var refusal *sessionError
	if errors.As(err, &refusal) {
		http.Error(w, refusal.message, refusal.status)
		return
	}
	http.Error(w, "Session access unavailable", http.StatusServiceUnavailable)
}

func (h *Hub) createPinnedSession(w http.ResponseWriter, r *http.Request, member hubDevice, modelID string) string {
	node := h.accountWorker(w, r, member)
	if node == nil {
		return ""
	}
	id, _, err := h.openPinnedSession(r.Context(), node, member, modelID, sessionOrigin{})
	if err != nil {
		writeSessionError(w, err)
		return ""
	}
	return id
}

// pinSessionModel resolves the model a new session on node will use. An empty
// modelID or the worker's own model keeps the worker model; anything else must
// be a ready hosted model on a worker that supports hosted inference. It
// returns the model stored on the Hub and the model ID sent to the worker.
func (h *Hub) pinSessionModel(ctx context.Context, node *Node, modelID string) (pinned, worker string, err error) {
	if modelID == "" || modelID == node.Model {
		if node.Model == "" {
			return "", "", &sessionError{http.StatusConflict, "Choose a compatible worker model"}
		}
		return node.Model, "", nil
	}
	if !sessionIdentifier.MatchString(modelID) || !slices.Contains(node.Engines, hostedEngine) {
		return "", "", &sessionError{http.StatusConflict, "Choose a compatible worker model"}
	}
	var id string
	err = h.db.QueryRowContext(ctx, "SELECT id FROM hub_hosted_models WHERE id=?", modelID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", &sessionError{http.StatusConflict, "Hosted model does not exist"}
	}
	if err != nil || !h.hostedModelReady(id) {
		return "", "", &sessionError{http.StatusServiceUnavailable, "Hosted model unavailable on Hub"}
	}
	pinned = provider.HostedModelPrefix + id
	return pinned, pinned, nil
}

// openPinnedSession creates a session on node in the worker's own workspace and
// records it as owned by member. It returns the session ID and pinned model.
func (h *Hub) openPinnedSession(ctx context.Context, node *Node, member hubDevice, modelID string, origin sessionOrigin) (string, string, error) {
	pinnedModel, workerModel, err := h.pinSessionModel(ctx, node, modelID)
	if err != nil {
		return "", "", err
	}
	// The worker's canonical directory is authoritative. A client path is
	// neither forwarded to the worker nor stored as a workspace.
	pinned, err := json.Marshal(map[string]string{"project_path": node.Workspace, "model_id": workerModel})
	if err != nil {
		return "", "", &sessionError{http.StatusInternalServerError, "Invalid worker workspace"}
	}
	upstream, err := h.accountWorkerRequest(ctx, node, http.MethodPost, "/api/sessions", pinned)
	if err != nil {
		return "", "", &sessionError{http.StatusBadGateway, "Worker could not create session"}
	}
	defer upstream.Body.Close()
	if upstream.StatusCode != http.StatusOK && upstream.StatusCode != http.StatusCreated {
		return "", "", &sessionError{http.StatusBadGateway, "Worker rejected session creation"}
	}
	var result struct {
		ID string `json:"session_id"`
	}
	if err := json.NewDecoder(io.LimitReader(upstream.Body, 4096)).Decode(&result); err != nil || !sessionIdentifier.MatchString(result.ID) {
		return "", "", &sessionError{http.StatusBadGateway, "Worker returned an invalid session ID"}
	}
	if err := h.recordAccountSession(ctx, node, member, result.ID, pinnedModel, origin); err != nil {
		// A session without a Hub record cannot be resumed through an account.
		// Do not delete on conflict, since the ID could belong to another member.
		return "", "", &sessionError{http.StatusServiceUnavailable, "Could not record session ownership"}
	}
	return result.ID, pinnedModel, nil
}

func (h *Hub) recordAccountSession(ctx context.Context, node *Node, member hubDevice, id, model string, origin sessionOrigin) error {
	now := time.Now().UnixMilli()
	_, err := h.db.ExecContext(ctx, `INSERT INTO hub_auth_sessions
 (worker_id,id,member_id,workspace,model,title,created_at,updated_at,dispatch_depth,dispatched_from) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		node.ID, id, member.memberID, node.Workspace, model, origin.title, now, now, origin.depth, origin.from)
	return err
}

// recordedSessionOrigin returns the dispatch origin of a recorded session, so
// a branch keeps its parent's depth and cannot reset the loop limit.
func (h *Hub) recordedSessionOrigin(ctx context.Context, workerID, id string) (sessionOrigin, error) {
	var origin sessionOrigin
	err := h.db.QueryRowContext(ctx, "SELECT dispatch_depth,dispatched_from FROM hub_auth_sessions WHERE worker_id=? AND id=?",
		workerID, id).Scan(&origin.depth, &origin.from)
	return origin, err
}
