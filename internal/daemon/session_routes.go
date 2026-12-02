// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectPath string `json:"project_path"`
		ModelID     string `json:"model_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if s.pairedWorkspace != "" && req.ProjectPath != s.pairedWorkspace {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "session workspace does not match this worker"})
		return
	}
	if _, hosted := provider.HostedModelID(req.ModelID); hosted && s.hostedProvider == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this worker is not paired for hosted inference"})
		return
	}
	modelID := req.ModelID
	if modelID == "" {
		modelID = s.modelID
	}
	sess, err := s.store.CreateSession(req.ProjectPath, modelID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.debugf("session created id=%s model=%s", sess.ID, modelID)
	writeJSON(w, http.StatusOK, map[string]string{"session_id": sess.ID})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSession(id)
	if err != nil {
		// Try prefix match
		sess, err = s.store.FindSessionByPrefix(id)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	// Try to find the session first (supports prefix match)
	sess, err := s.store.GetSession(id)
	if err != nil {
		sess, err = s.store.FindSessionByPrefix(id)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
	}

	if status, err := s.stopSession(sess.ID); err != nil {
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.deleting, sess.ID)
		s.mu.Unlock()
	}()

	if err := s.store.DeleteSession(sess.ID); err != nil {
		s.errorf("worker: delete session %s: %v", sess.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete the session"})
		return
	}
	// Drop the replay buffer too: it holds the deleted session's recent events.
	s.broadcasters.Delete(sess.ID)

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// stopSession refuses new turns for sessionID, cancels the running one and
// waits for it to stop writing, then drops the session's agent. On success
// the session stays marked as deleting; the caller clears the mark.
func (s *Server) stopSession(sessionID string) (int, error) {
	s.mu.Lock()
	if s.deleting[sessionID] {
		s.mu.Unlock()
		return http.StatusConflict, errors.New("this session is already being deleted")
	}
	if s.deleting == nil {
		s.deleting = make(map[string]bool)
	}
	s.deleting[sessionID] = true
	turn := s.activeSubmissions[sessionID]
	ag := s.agents[sessionID]
	s.mu.Unlock()

	if turn != nil {
		turn.cancel()
		if ag != nil {
			ag.Cancel()
		}
		timer := time.NewTimer(sessionStopTimeout)
		defer timer.Stop()
		select {
		case <-turn.done:
		case <-timer.C:
			s.mu.Lock()
			delete(s.deleting, sessionID)
			s.mu.Unlock()
			return http.StatusConflict, errors.New("the session's turn is still stopping; try deleting it again shortly")
		}
	}

	s.mu.Lock()
	delete(s.agents, sessionID)
	s.mu.Unlock()
	return http.StatusOK, nil
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	project := r.URL.Query().Get("project")
	limitStr := r.URL.Query().Get("limit")
	limit := 10
	if limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
			limit = n
		}
	}
	sessions, err := s.store.ListSessions(project, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if sessions == nil {
		sessions = []domain.Session{}
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (s *Server) handleToggleStar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	// Try to find the session first (supports prefix match)
	sess, err := s.store.GetSession(id)
	if err != nil {
		sess, err = s.store.FindSessionByPrefix(id)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
	}

	// Parse optional request body to set specific star state
	var req struct {
		Starred *bool `json:"starred,omitempty"`
	}
	if r.Body != nil && r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			// Ignore decode errors -optional body
			req.Starred = nil
		}
	}

	var newStarred bool
	if req.Starred != nil {
		// Set specific state
		if err := s.store.SetSessionStar(sess.ID, *req.Starred); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		newStarred = *req.Starred
	} else {
		// Toggle
		newStarred, err = s.store.ToggleSessionStar(sess.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}

	s.debugf("session %s starred=%v", sess.ID, newStarred)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"starred": newStarred,
	})
}

func (s *Server) handleListStarred(w http.ResponseWriter, r *http.Request) {
	limitStr := r.URL.Query().Get("limit")
	limit := 50
	if limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
			limit = n
		}
	}
	sessions, err := s.store.ListStarredSessions(limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if sessions == nil {
		sessions = []domain.Session{}
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (s *Server) handleGetMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msgs, err := s.store.GetMessages(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, timedMessages(msgs))
}

// timedMessage is a transcript message as the messages route sends it: the
// message's own fields plus when it was stored, which the Hub's session
// pages show. Clients that decode domain.TranscriptMessage ignore the time.
type timedMessage struct {
	domain.TranscriptMessage
	At time.Time `json:"created_at,omitzero"`
}

// timedMessages adds each message's stored time. No messages stays null, as
// the route has always answered for an empty session.
func timedMessages(msgs []domain.TranscriptMessage) []timedMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]timedMessage, len(msgs))
	for i, msg := range msgs {
		out[i] = timedMessage{TranscriptMessage: msg, At: msg.CreatedAt}
	}
	return out
}

func (s *Server) handleSetModel(w http.ResponseWriter, r *http.Request) {
	if s.hostedProvider != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "choose a new model through the enrolled Hub"})
		return
	}
	sessionID := r.PathValue("id")
	var req struct {
		Label   string `json:"label"`
		ModelID string `json:"model_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	// Resolve provider from the selected model spec so daemon and TUI stay aligned.
	spec := strings.TrimSpace(req.Label)
	if spec == "" {
		spec = strings.TrimSpace(req.ModelID)
	}
	currentProvider := ""
	if s.provider != nil {
		currentProvider = s.provider.Name()
	}
	newProviderName, resolvedModelID := provider.ResolveProviderAndModel(spec, currentProvider)
	newProvider, provErr := provider.GetProvider(newProviderName)
	if provErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": provErr.Error()})
		return
	}

	s.mu.Lock()
	newAPIKey := s.apiKey
	if key, err := config.LoadProviderAPIKey(*s.prefs, newProviderName); err == nil {
		newAPIKey = key
	}
	s.modelID = resolvedModelID
	s.modelLabel = req.Label
	s.provider = newProvider
	s.apiKey = newAPIKey
	if s.prefs != nil {
		s.prefs.Model = req.Label
		s.prefs.Provider = newProviderName
	}
	ag, ok := s.agents[sessionID]
	s.mu.Unlock()

	if ok {
		ag.SetProvider(newProvider, newAPIKey)
		ag.SetModel(req.Label, resolvedModelID)
	} else {
		if err := s.store.UpdateSessionModel(sessionID, resolvedModelID); err != nil {
			s.errorf("worker: update session model: %v", err)
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":   "ok",
		"label":    req.Label,
		"model_id": req.ModelID,
	})
}

func (s *Server) handleSetTitle(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if err := s.store.UpdateSessionTitle(sessionID, req.Title); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	// Mark the agent as user-renamed so auto-title doesn't overwrite.
	s.mu.Lock()
	if ag, ok := s.agents[sessionID]; ok {
		ag.SetUserRenamed()
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"title":  req.Title,
	})
}

func (s *Server) handleSetTags(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	var req struct {
		Tags string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if err := s.store.UpdateSessionTags(sessionID, req.Tags); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"tags":   req.Tags,
	})
}

func (s *Server) handleBranch(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	var req struct {
		AtSequence int `json:"at_sequence"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	newSess, err := s.store.BranchSession(sessionID, req.AtSequence)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, newSess)
}

func (s *Server) handleConsult(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")

	var req struct {
		Summary string `json:"summary"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Summary) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "summary is required"})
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

	response, err := ag.Consult(req.Summary)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	s.mu.Lock()
	modelConsult := ""
	if s.prefs != nil {
		modelConsult = s.prefs.ModelConsult
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{
		"model":    modelConsult,
		"response": response,
	})
}

func (s *Server) handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	s.mu.Lock()
	ag, ok := s.agents[sessionID]
	s.mu.Unlock()

	running := false
	var bgJobs []tools.BackgroundJobStatus
	if ok {
		running = ag.IsRunning()
		bgJobs = ag.BackgroundJobs()
	}
	if bgJobs == nil {
		bgJobs = []tools.BackgroundJobStatus{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session_id":      sessionID,
		"agent_running":   running,
		"background_jobs": bgJobs,
		// A flag only: a shared Hub member sees that approval is needed on
		// the worker, never the commands (see mcp_trust.go).
		"mcp_trust_pending": s.mcpTrustPending(),
	})
}
