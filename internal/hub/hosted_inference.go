// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

// hostedExecutionLifetime is how long a turn's execution grant stays valid
// after it is issued or last used. Each model call that passes the full
// authorization check extends it, so a long turn (a parallel pipeline of
// sub-agents, say) keeps its grant while it keeps calling the model; the
// worker still closes the grant when the turn ends.
const hostedExecutionLifetime = 20 * time.Minute

// hostedExecutionCap is the most a grant can live from when it was issued,
// however busy the turn keeps it. After that the member sends again.
const hostedExecutionCap = 4 * time.Hour
const maxHostedRequestBytes = 16 << 20

func (h *Hub) issueHostedExecution(ctx context.Context, workerID, sessionID, modelID string) (string, error) {
	secret, digest, err := newHubCredential()
	if err != nil {
		return "", err
	}
	now := time.Now()
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM hub_inference_grants WHERE expires_at <= ?", now.UnixMilli()); err != nil {
		return "", err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO hub_inference_grants(digest,worker_id,session_id,model_id,expires_at,issued_at)
 SELECT ?,s.worker_id,s.id,m.id,?,? FROM hub_auth_sessions s JOIN hub_hosted_models m ON m.id=?
 WHERE s.worker_id=? AND s.id=? AND s.model=?`,
		digest[:], now.Add(hostedExecutionLifetime).UnixMilli(), now.UnixMilli(), modelID, workerID, sessionID, provider.HostedModelPrefix+modelID)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if count != 1 {
		return "", errHubCredential
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return secret, nil
}

func (h *Hub) inferenceWorker(w http.ResponseWriter, r *http.Request) (hubDevice, bool) {
	if !h.accountRoute(w, r) {
		return hubDevice{}, false
	}
	device, err := authenticateHubDevice(r.Context(), h.db, accountBearer(r), workerDevice, time.Now())
	if errors.Is(err, errHubCredential) || (err == nil && device.workerID != r.PathValue("id")) {
		http.Error(w, "Worker sign-in required", http.StatusUnauthorized)
		return hubDevice{}, false
	}
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return hubDevice{}, false
	}
	return device, true
}

func hostedExecutionDigest(r *http.Request) ([]byte, bool) {
	secret := r.Header.Get(provider.HostedGrantHeader)
	if len(secret) != base64.RawURLEncoding.EncodedLen(32) {
		return nil, false
	}
	digest := sha256.Sum256([]byte(secret))
	return digest[:], true
}

func (h *Hub) streamHostedInference(w http.ResponseWriter, r *http.Request) {
	worker, ok := h.inferenceWorker(w, r)
	if !ok {
		return
	}
	digest, ok := hostedExecutionDigest(r)
	if !ok {
		http.Error(w, "Execution grant required", http.StatusForbidden)
		return
	}
	var input provider.HostedStreamRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHostedRequestBytes)).Decode(&input); err != nil ||
		!sessionIdentifier.MatchString(input.SessionID) || !sessionIdentifier.MatchString(input.ModelID) {
		http.Error(w, "Invalid model request", http.StatusBadRequest)
		return
	}
	var model hostedModel
	var expires, issued int64
	err := h.db.QueryRowContext(r.Context(), `
 SELECT m.id,m.provider,m.upstream_model,g.expires_at,g.issued_at
 FROM hub_inference_grants g JOIN hub_hosted_models m ON m.id=g.model_id
 JOIN hub_auth_sessions s ON s.worker_id=g.worker_id AND s.id=g.session_id
 JOIN hub_auth_members a ON a.id=s.member_id AND a.revoked_at IS NULL
 WHERE g.digest=? AND g.worker_id=? AND g.session_id=? AND g.model_id=? AND g.expires_at>?
 AND (a.role IN `+administratorRolesSQL+` OR EXISTS(SELECT 1 FROM hub_auth_worker_grants p
   WHERE p.member_id=a.id AND p.worker_id=g.worker_id))`,
		digest, worker.workerID, input.SessionID, input.ModelID, time.Now().UnixMilli()).Scan(&model.ID, &model.Provider, &model.Upstream, &expires, &issued)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Execution grant expired or denied", http.StatusForbidden)
		return
	}
	if err != nil || h.accounts.modelSecrets == nil {
		http.Error(w, "Hosted model unavailable", http.StatusServiceUnavailable)
		return
	}
	if expires, err = h.renewHostedExecution(r.Context(), digest, expires, issued, time.Now()); err != nil {
		http.Error(w, "Hosted model unavailable", http.StatusServiceUnavailable)
		return
	}
	credential, err := h.accounts.modelSecrets.Get(model.ID)
	if err != nil || credential == "" {
		http.Error(w, "Hosted model needs a provider key", http.StatusServiceUnavailable)
		return
	}
	factory := h.accounts.modelProvider
	if factory == nil {
		factory = hostedUpstream
	}
	upstream, err := factory(model.Provider)
	if err != nil {
		http.Error(w, "Hosted model provider unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), time.UnixMilli(expires))
	defer cancel()
	report := func(err error) {
		detail := err.Error()
		if len(detail) > 500 {
			detail = detail[:500] + "..."
		}
		h.warnf("hosted model %s/%s failed: %s", model.Provider, model.Upstream, detail)
	}
	streamHostedModel(ctx, cancel, w, upstream, model.Upstream, credential, input, report)
}

// renewHostedExecution extends an authorized grant to a full lifetime from
// now, but never past hostedExecutionCap after it was issued, and returns
// its new expiry. Only a grant that is still live is extended; a grant
// closed meanwhile stays closed.
func (h *Hub) renewHostedExecution(ctx context.Context, digest []byte, expires, issued int64, now time.Time) (int64, error) {
	renewed := min(now.Add(hostedExecutionLifetime).UnixMilli(), time.UnixMilli(issued).Add(hostedExecutionCap).UnixMilli())
	if renewed <= expires {
		return expires, nil
	}
	result, err := h.db.ExecContext(ctx, "UPDATE hub_inference_grants SET expires_at=? WHERE digest=? AND expires_at>? AND expires_at<?",
		renewed, digest, now.UnixMilli(), renewed)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return expires, err
	}
	return renewed, nil
}

// streamHostedModel runs one inference request upstream and streams it to
// the worker. report receives the provider's own error for the Hub log; the
// worker, and so the member, gets a plain message without provider details.
func streamHostedModel(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, upstream provider.Provider, model, credential string, req provider.HostedStreamRequest, report func(error)) {
	w.Header().Set("Content-Type", provider.HostedStreamMediaType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	emit := func(event provider.HostedStreamEvent) {
		if ctx.Err() != nil {
			return
		}
		if err := encoder.Encode(event); err != nil {
			cancel()
			return
		}
		if err := controller.Flush(); err != nil {
			cancel()
		}
	}
	blocks, reason, usage, err := upstream.StreamMessage(ctx, credential, model, req.History, req.Tools, req.System, provider.StreamCallbacks{
		OnText:     func(delta string) { emit(provider.HostedStreamEvent{Kind: "text", Text: delta}) },
		OnThinking: func(delta string) { emit(provider.HostedStreamEvent{Kind: "thinking", Text: delta}) },
	})
	if err != nil {
		if ctx.Err() == nil && report != nil {
			report(err)
		}
		emit(provider.HostedStreamEvent{Kind: "error", Text: hostedFailureMessage(err)})
		return
	}
	emit(provider.HostedStreamEvent{Kind: "result", Blocks: blocks, StopReason: reason, Usage: &usage})
}

func (h *Hub) closeHostedInference(w http.ResponseWriter, r *http.Request) {
	worker, ok := h.inferenceWorker(w, r)
	if !ok {
		return
	}
	digest, ok := hostedExecutionDigest(r)
	if !ok {
		http.Error(w, "Execution grant required", http.StatusForbidden)
		return
	}
	if _, err := h.db.ExecContext(r.Context(), "DELETE FROM hub_inference_grants WHERE digest=? AND worker_id=?", digest, worker.workerID); err != nil {
		http.Error(w, "Could not close inference grant", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
