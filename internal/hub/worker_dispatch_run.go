// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/sse"
)

// DispatchRequest is the body of POST /api/worker/dispatch.
type DispatchRequest struct {
	Session string `json:"session"`
	Target  string `json:"target"`
	Prompt  string `json:"prompt"`
	Model   string `json:"model,omitempty"`
}

// Dispatch outcomes reported in DispatchResult.Status.
const (
	DispatchCompleted = "completed"
	DispatchFailed    = "failed"
	DispatchWaiting   = "waiting_for_approval"
	DispatchTimedOut  = "timed_out"
)

// DispatchResult is the response of POST /api/worker/dispatch. The Hub waits
// for the remote turn and returns its assistant text in one response.
type DispatchResult struct {
	SessionID string `json:"session_id"`
	WorkerID  string `json:"worker_id"`
	Worker    string `json:"worker"`
	Model     string `json:"model"`
	Status    string `json:"status"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
	AskPrompt string `json:"ask_prompt,omitempty"`
}

// workerDispatch serves POST /api/worker/dispatch.
func (h *Hub) workerDispatch(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var req DispatchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxDispatchBody)).Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Dispatch request is too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Invalid dispatch request", http.StatusBadRequest)
		return
	}
	req.Target, req.Model = strings.TrimSpace(req.Target), strings.TrimSpace(req.Model)
	switch {
	case strings.TrimSpace(req.Prompt) == "":
		http.Error(w, "A prompt is required", http.StatusBadRequest)
		return
	case len(req.Prompt) > maxDispatchPrompt:
		http.Error(w, fmt.Sprintf("The prompt is longer than %d KB", maxDispatchPrompt>>10), http.StatusRequestEntityTooLarge)
		return
	case req.Target == "" || len(req.Target) > 256 || len(req.Model) > 256:
		http.Error(w, "Name the target worker", http.StatusBadRequest)
		return
	}
	caller, ok := h.authorizeDispatchCaller(w, r, req.Session)
	if !ok {
		return
	}
	if caller.origin.depth > maxDispatchDepth {
		http.Error(w, "This session was itself dispatched from another worker, so it cannot dispatch again", http.StatusForbidden)
		return
	}
	nodes, err := h.accountWorkers(r.Context(), caller.owner)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	target, refusal := resolvePeer(nodes, req.Target)
	if refusal != nil {
		http.Error(w, refusal.message, refusal.status)
		return
	}
	if target.ID == caller.worker.ID {
		http.Error(w, "A worker cannot dispatch to itself", http.StatusBadRequest)
		return
	}
	if target.Status != StatusOnline || target.Endpoint == "" || target.Workspace == "" {
		http.Error(w, "Worker "+target.Name+" is offline", http.StatusServiceUnavailable)
		return
	}
	if _, err := h.workerTarget(target); err != nil {
		http.Error(w, "Worker "+target.Name+" has no usable address", http.StatusServiceUnavailable)
		return
	}
	if !h.dispatches.acquire(caller.owner.memberID) {
		http.Error(w, fmt.Sprintf("The session owner already has %d dispatches running; wait for one to finish", maxMemberDispatches), http.StatusTooManyRequests)
		return
	}
	defer h.dispatches.release(caller.owner.memberID)

	ctx, cancel := context.WithTimeout(r.Context(), dispatchTimeout)
	defer cancel()
	origin := sessionOrigin{depth: caller.origin.depth + 1, from: caller.worker.ID, title: dispatchTitle(caller.worker.Name, req.Prompt)}
	sessionID, model, err := h.openPinnedSession(ctx, target, caller.owner, req.Model, origin)
	if err != nil {
		writeSessionError(w, err)
		return
	}
	var grant string
	if modelID, hosted := provider.HostedModelID(model); hosted {
		// Issued exactly as for a member's own submit, bound to the new session.
		if grant, err = h.issueHostedExecution(ctx, target.ID, sessionID, modelID); err != nil {
			http.Error(w, "Could not authorize hosted inference", http.StatusServiceUnavailable)
			return
		}
	}
	h.logf("dispatch: worker %s session %s -> worker %s session %s", caller.worker.ID, caller.session, target.ID, sessionID)
	result := runDispatchTurn(ctx, h.workerClient(0), target, sessionID, req.Prompt, grant)
	result.WorkerID, result.Worker, result.Model = target.ID, target.Name, model
	if _, err := h.db.ExecContext(context.WithoutCancel(ctx), "UPDATE hub_auth_sessions SET updated_at=? WHERE worker_id=? AND id=?",
		time.Now().UnixMilli(), target.ID, sessionID); err != nil {
		h.logf("updating dispatched session %s: %v", sessionID, err)
	}
	writeHubJSON(w, http.StatusOK, result)
}

// dispatchTitle labels a dispatched session in the owner's session lists.
func dispatchTitle(from, prompt string) string {
	summary := strings.Join(strings.Fields(prompt), " ")
	if len(summary) > 60 {
		cut := 60
		for cut > 0 && !utf8.RuneStart(summary[cut]) {
			cut--
		}
		summary = strings.TrimSpace(summary[:cut]) + "..."
	}
	return "Dispatched from " + from + ": " + summary
}

// runDispatchTurn submits prompt to the new session and collects the assistant
// text until the turn ends, the agent asks for approval, or ctx expires.
func runDispatchTurn(ctx context.Context, client *http.Client, target *Node, sessionID, prompt, grant string) DispatchResult {
	result := DispatchResult{SessionID: sessionID, Status: DispatchCompleted}
	body, err := json.Marshal(map[string]string{"text": prompt})
	if err != nil {
		return DispatchResult{SessionID: sessionID, Status: DispatchFailed, Error: "could not encode prompt"}
	}
	stream, stop := context.WithCancel(ctx)
	defer stop()
	req, err := http.NewRequestWithContext(stream, http.MethodPost, target.Endpoint+"/api/sessions/"+sessionID+"/submit", bytes.NewReader(body))
	if err != nil {
		return DispatchResult{SessionID: sessionID, Status: DispatchFailed, Error: "invalid worker endpoint"}
	}
	req.Header.Set("Authorization", "Bearer "+target.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Idempotency-Key", domain.NewUUID())
	if grant != "" {
		req.Header.Set(provider.HostedGrantHeader, grant)
	}
	// No client timeout: ctx bounds the whole turn.
	resp, err := client.Do(req)
	if err != nil {
		return dispatchStopped(ctx, client, target, result, "worker request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		result.Status, result.Error = DispatchFailed, fmt.Sprintf("worker rejected the prompt (HTTP %d)", resp.StatusCode)
		return result
	}
	var text strings.Builder
	parseErr := sse.ParseStream(resp.Body, func(evt sse.Event) {
		switch evt.Type {
		case "delta":
			appendCapped(&text, evt.DeltaText, &result.Truncated)
		case "error":
			result.Status, result.Error = DispatchFailed, evt.ErrorMsg
		case "ask_user":
			// Nobody on this path can approve. The session stays open and
			// waiting, so its owner can answer from the terminal.
			result.Status, result.AskPrompt = DispatchWaiting, evt.AskPrompt
			stop()
		case "done":
			stop()
		}
	})
	result.Text = text.String()
	if parseErr != nil && result.Status != DispatchWaiting && stream.Err() == nil {
		return dispatchStopped(ctx, client, target, result, "worker stream ended early")
	}
	if ctx.Err() != nil && result.Status == DispatchCompleted {
		return dispatchStopped(ctx, client, target, result, "")
	}
	return result
}

// dispatchStopped reports a turn that did not finish. On timeout it asks the
// target worker to cancel the turn so it does not keep running unobserved.
func dispatchStopped(ctx context.Context, client *http.Client, target *Node, result DispatchResult, reason string) DispatchResult {
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		result.Status, result.Error = DispatchFailed, reason
		return result
	}
	result.Status = DispatchTimedOut
	result.Error = fmt.Sprintf("the remote turn did not finish within %s and was cancelled", dispatchTimeout)
	cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cancelCtx, http.MethodPost, target.Endpoint+"/api/sessions/"+result.SessionID+"/cancel", strings.NewReader("{}"))
	if err != nil {
		return result
	}
	req.Header.Set("Authorization", "Bearer "+target.Token)
	req.Header.Set("Content-Type", "application/json")
	if resp, err := client.Do(req); err == nil {
		resp.Body.Close()
	}
	return result
}

// appendCapped appends s to b without exceeding maxDispatchOutput bytes or
// splitting a UTF-8 sequence.
func appendCapped(b *strings.Builder, s string, truncated *bool) {
	room := maxDispatchOutput - b.Len()
	if len(s) <= room {
		b.WriteString(s)
		return
	}
	*truncated = true
	for room > 0 && !utf8.RuneStart(s[room]) {
		room--
	}
	if room > 0 {
		b.WriteString(s[:room])
	}
}
