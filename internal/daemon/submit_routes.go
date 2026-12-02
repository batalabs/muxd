// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/docread"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// handleSessionEvents subscribes to ongoing session events for reconnection support.
// Returns recent events and streams new events if the session is running.
func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")

	// Verify session exists
	_, err := s.store.GetSession(sessionID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}

	broadcaster := s.broadcasters.GetOrCreate(sessionID)

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming not supported"})
		return
	}

	// First, send session status
	running := broadcaster.IsRunning()
	writeSSE(w, flusher, "status", map[string]bool{"running": running})

	// Subscribe to new events
	ch, recentEvents := broadcaster.Subscribe()
	defer broadcaster.Unsubscribe(ch)

	// Replay recent events (last 100 events)
	if replayEvents(w, flusher, recentEvents) {
		return // Agent already finished, all events replayed
	}

	// If session is not running, just return recent events and close
	if !running {
		writeSSE(w, flusher, "done", map[string]string{"status": "idle"})
		return
	}

	// Stream new events until session stops or client disconnects
	streamEvents(r.Context(), w, flusher, ch)
}

// submitRequest is the body of POST /api/sessions/{id}/submit. Its JSON
// encoding is hashed for idempotency, so field order and tags must stay stable.
type submitRequest struct {
	Text      string        `json:"text"`
	Mode      string        `json:"mode,omitempty"`
	ToolScope string        `json:"tool_scope,omitempty"` // JSON: ["file_read","grep",...] for workers
	MaxTokens int           `json:"max_tokens,omitempty"` // max tokens per turn (worker scope)
	MaxCost   float64       `json:"max_cost,omitempty"`   // max cost per turn in USD (worker scope)
	MaxIters  int           `json:"max_iters,omitempty"`  // max agent loop iterations (worker scope)
	Images    []submitImage `json:"images,omitempty"`
}

type submitImage struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// handleSubmit runs the agent loop in a background goroutine and streams events as SSE.
// The agent continues running even if the client disconnects (e.g., iOS app backgrounded).
// Clients can reconnect via the /events endpoint to resume the stream.
func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")

	var req submitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": submitTooLargeMessage})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Images) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty text"})
		return
	}

	ag, err := s.getOrCreateAgent(sessionID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errSessionNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming not supported"})
		return
	}

	key := r.Header.Get("Idempotency-Key")
	turn := s.reserveSubmit(w, sessionID, key, req)
	if turn == nil {
		return
	}
	var failed atomic.Bool

	// Get broadcaster for this session (for reconnection support)
	broadcaster := s.broadcasters.GetOrCreate(sessionID)
	broadcaster.Clear()
	broadcaster.SetRunning(true)

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	s.debugf("submit session=%s len=%d images=%d", sessionID, len(req.Text), len(req.Images))

	// Events only go to the broadcaster. This decouples the agent lifecycle
	// from the HTTP connection so the agent keeps running after a disconnect.
	onEvent := s.turnEventHandler(sessionID, broadcaster, &failed)
	s.applySubmitScope(ag, req)

	// Subscribe before starting the agent so no events are missed.
	ch, recentEvents := broadcaster.Subscribe()
	defer broadcaster.Unsubscribe(ch)

	// Run agent in a background goroutine, completely decoupled from HTTP lifecycle.
	executionGrant := r.Header.Get(provider.HostedGrantHeader)
	go func() {
		defer close(turn.done) // last: the turn has stopped writing to the store
		ctx := turn.ctx
		if executionGrant != "" && s.closeHosted != nil {
			ctx = provider.WithHostedExecution(ctx, sessionID, executionGrant)
			defer s.closeHosted(executionGrant)
		}
		defer s.finishTurn(sessionID, key, turn, &failed, broadcaster)

		if len(req.Images) > 0 {
			ag.SubmitBlocksContext(ctx, submitBlocks(req), onEvent)
		} else {
			ag.SubmitContext(ctx, req.Text, onEvent)
		}
	}()

	// Replay any events that arrived before subscribe (should be empty for fresh turn).
	if replayEvents(w, flusher, recentEvents) {
		return
	}
	// If the client disconnects (iOS backgrounded), the handler returns but the
	// agent goroutine keeps running.
	streamEvents(r.Context(), w, flusher, ch)
}

// finishTurn records the submission outcome and releases the session's turn state.
func (s *Server) finishTurn(sessionID, key string, turn *activeSubmission, failed *atomic.Bool, broadcaster *SessionBroadcaster) {
	if key != "" {
		status := "completed"
		if turn.ctx.Err() != nil {
			status = "cancelled"
		} else if failed.Load() {
			status = "failed"
		}
		if err := s.store.FinishSubmission(sessionID, key, status); err != nil {
			s.errorf("finish submission: %v", err)
		}
	}
	turn.cancel()
	s.mu.Lock()
	for id, ask := range s.askChans {
		if ask.sessionID == sessionID {
			delete(s.askChans, id)
		}
	}
	broadcaster.Broadcast(BroadcastEvent{
		Type:      "done",
		Data:      map[string]string{"status": "complete"},
		Timestamp: time.Now(),
	})
	broadcaster.SetRunning(false)
	delete(s.activeSubmissions, sessionID)
	s.mu.Unlock()
}

// turnEventHandler returns the agent callback for one turn. It registers
// pending ask_user prompts, records failures and broadcasts every event.
func (s *Server) turnEventHandler(sessionID string, broadcaster *SessionBroadcaster, failed *atomic.Bool) func(agent.Event) {
	return func(evt agent.Event) {
		var be BroadcastEvent
		switch evt.Kind {
		case agent.EventAskUser:
			askID := domain.NewUUID()
			s.mu.Lock()
			s.askChans[askID] = sessionAsk{sessionID, evt.AskResponse}
			s.mu.Unlock()
			be = BroadcastEvent{Type: "ask_user", Data: map[string]string{
				"ask_id": askID,
				"prompt": evt.AskPrompt,
			}}
		case agent.EventError:
			failed.Store(true)
			data := errorEventData(evt.Err)
			s.errorf("error session=%s: %s", sessionID, data["error"])
			be = BroadcastEvent{Type: "error", Data: data}
		default:
			var ok bool
			if be, ok = broadcastEventFor(evt); !ok {
				return
			}
		}
		be.Timestamp = time.Now()
		broadcaster.Broadcast(be)
	}
}

// broadcastEventFor maps a stateless agent event to its SSE form. It reports
// false for events that are not streamed to clients.
func broadcastEventFor(evt agent.Event) (BroadcastEvent, bool) {
	switch evt.Kind {
	case agent.EventThinkingDelta:
		return BroadcastEvent{Type: "thinking_delta", Data: map[string]string{"text": evt.ThinkingText}}, true
	case agent.EventDelta:
		return BroadcastEvent{Type: "delta", Data: map[string]string{"text": evt.DeltaText}}, true
	case agent.EventToolStart:
		return BroadcastEvent{Type: "tool_start", Data: map[string]any{
			"tool_use_id": evt.ToolUseID,
			"tool_name":   evt.ToolName,
			"tool_input":  evt.ToolInput,
		}}, true
	case agent.EventToolDone:
		return BroadcastEvent{Type: "tool_done", Data: map[string]any{
			"tool_use_id": evt.ToolUseID,
			"tool_name":   evt.ToolName,
			"result":      evt.ToolResult,
			"is_error":    evt.ToolIsError,
		}}, true
	case agent.EventStreamDone:
		return BroadcastEvent{Type: "stream_done", Data: map[string]any{
			"input_tokens":                evt.InputTokens,
			"output_tokens":               evt.OutputTokens,
			"cache_creation_input_tokens": evt.CacheCreationInputTokens,
			"cache_read_input_tokens":     evt.CacheReadInputTokens,
			"stop_reason":                 evt.StopReason,
		}}, true
	case agent.EventRetrying:
		return BroadcastEvent{Type: "retrying", Data: map[string]any{
			"attempt": evt.RetryAttempt,
			"wait_ms": evt.RetryAfter.Milliseconds(),
			"message": evt.RetryMessage,
		}}, true
	case agent.EventPipelineProgress:
		return pipelineProgressEvent(evt.Pipeline), true
	case agent.EventTurnDone:
		return BroadcastEvent{Type: "turn_done", Data: map[string]string{"stop_reason": evt.StopReason}}, true
	case agent.EventCompacted:
		return BroadcastEvent{Type: "compacted", Data: map[string]string{"model": evt.ModelUsed}}, true
	case agent.EventTitled:
		return BroadcastEvent{Type: "titled", Data: map[string]string{
			"title": evt.NewTitle,
			"tags":  evt.NewTags,
			"model": evt.ModelUsed,
		}}, true
	}
	return BroadcastEvent{}, false
}

// applySubmitScope applies the chat mode and worker scope limits of a submission.
func (s *Server) applySubmitScope(ag *agent.Service, req submitRequest) {
	if req.Mode != "" {
		s.debugf("setting chat mode: %s", req.Mode)
		ag.SetChatMode(req.Mode)
	}
	if req.ToolScope != "" {
		var toolNames []string
		if err := json.Unmarshal([]byte(req.ToolScope), &toolNames); err == nil && len(toolNames) > 0 {
			s.debugf("setting tool scope: %d tools allowed", len(toolNames))
			ag.SetAllowedTools(toolNames)
		}
	}
	if req.MaxTokens > 0 {
		ag.SetMaxTokensPerTurn(req.MaxTokens)
	}
	if req.MaxCost > 0 {
		ag.SetMaxCostPerTurn(req.MaxCost)
	}
	if req.MaxIters > 0 {
		ag.SetMaxIterations(req.MaxIters)
	}
}

// submitBlocks converts attached images and PDFs plus the prompt text into content blocks.
func submitBlocks(req submitRequest) []domain.ContentBlock {
	var blocks []domain.ContentBlock
	for _, img := range req.Images {
		blockType := "image"
		extractedText := ""
		if img.MediaType == "application/pdf" {
			blockType = "document"
			// Extract text as a fallback for providers without document blocks.
			if pdfBytes, err := base64.StdEncoding.DecodeString(img.Data); err == nil {
				if text, err := docread.ExtractPDFBytes(pdfBytes); err == nil {
					extractedText = text
				}
			}
		}
		blocks = append(blocks, domain.ContentBlock{
			Type:       blockType,
			Text:       extractedText,
			MediaType:  img.MediaType,
			Base64Data: img.Data,
			ImagePath:  img.Path,
		})
	}
	if strings.TrimSpace(req.Text) != "" {
		blocks = append(blocks, domain.ContentBlock{Type: "text", Text: strings.TrimSpace(req.Text)})
	}
	return blocks
}

// replayEvents writes buffered events and reports whether they included "done".
func replayEvents(w http.ResponseWriter, flusher http.Flusher, events []BroadcastEvent) bool {
	for _, evt := range events {
		writeSSE(w, flusher, evt.Type, evt.Data)
		if evt.Type == "done" {
			return true
		}
	}
	return false
}

// streamEvents forwards live events until "done", the channel closes or the
// client disconnects.
// streamKeepAlive is how often a turn's event stream carries a comment while
// no event is due, such as during a long tool call. A client that has seen
// one knows the worker is alive and can tell a stream that went silent.
var streamKeepAlive = 15 * time.Second

// streamKeepAliveComment is the comment line; clients look for it.
const streamKeepAliveComment = ": keepalive\n\n"

func streamEvents(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, ch <-chan BroadcastEvent) {
	ticker := time.NewTicker(streamKeepAlive)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := io.WriteString(w, streamKeepAliveComment); err != nil {
				return
			}
			flusher.Flush()
		case evt, ok := <-ch:
			if !ok {
				return
			}
			writeSSE(w, flusher, evt.Type, evt.Data)
			if evt.Type == "done" {
				return
			}
		}
	}
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	s.mu.Lock()
	ag, ok := s.agents[sessionID]
	turn := s.activeSubmissions[sessionID]
	if !ok {
		s.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no active agent for session"})
		return
	}
	if turn != nil {
		turn.cancel()
	}
	ag.Cancel()
	s.mu.Unlock()
	// Answer once the turn has stopped, so the client's next message is not
	// refused as "another submission is active". A tool that is slow to stop
	// gets cancelWaitLimit; after that the answer says it is still stopping.
	stopped := true
	if turn != nil {
		select {
		case <-turn.done:
		case <-time.After(s.cancelWait()):
			stopped = false
		case <-r.Context().Done():
			return
		}
	}
	status := "canceled"
	if !stopped {
		status = "stopping"
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

// cancelWaitLimit is how long a cancel waits for the turn to stop. It stays
// under the Hub's 10-second worker request timeout.
const cancelWaitLimit = 8 * time.Second

func (s *Server) cancelWait() time.Duration {
	if s.cancelWaitOverride > 0 {
		return s.cancelWaitOverride
	}
	return cancelWaitLimit
}

// handleRestoreWorktree undoes or redoes a turn's file changes. It holds the
// session for its duration, so it neither runs during a turn nor lets one start.
func (s *Server) handleRestoreWorktree(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	s.mu.Lock()
	ag := s.agents[sessionID]
	var hold *activeSubmission
	if ag != nil {
		hold = s.holdSessionLocked(sessionID)
	}
	s.mu.Unlock()
	if ag == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no checkpoint for this worker session"})
		return
	}
	if hold == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a turn is still running for this session; wait for it to finish or cancel it"})
		return
	}
	defer s.releaseSession(sessionID, hold)
	number, err := ag.RestoreWorktree(r.Pattern == "POST /api/sessions/{id}/redo")
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"turn": number})
}

func (s *Server) handleAskResponse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AskID  string `json:"ask_id"`
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	s.mu.Lock()
	ask, ok := s.askChans[req.AskID]
	ok = ok && ask.sessionID == r.PathValue("id")
	if ok {
		delete(s.askChans, req.AskID)
	}
	s.mu.Unlock()

	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown ask_id"})
		return
	}

	ask.response <- req.Answer
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// errorEventData is the payload of an "error" event. A classified provider
// failure also carries provider_error, so the terminal can explain it in
// plain language; older terminals read only "error".
func errorEventData(err error) map[string]any {
	data := map[string]any{"error": "unknown error"}
	if err == nil {
		return data
	}
	data["error"] = err.Error()
	if pe, ok := provider.AsProviderError(err); ok {
		data["provider_error"] = pe
	}
	return data
}
