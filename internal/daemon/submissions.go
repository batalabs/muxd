// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
)

var submissionKey = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

// activeSubmission is the one operation allowed to change a session's files
// at a time: an agent turn, or an undo or redo.
type activeSubmission struct {
	key    string
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed once the operation has stopped writing
}

func newActiveSubmission(key string) *activeSubmission {
	ctx, cancel := context.WithCancel(context.Background())
	return &activeSubmission{key: key, ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

// holdSessionLocked reserves sessionID for a non-turn operation. It returns
// nil when a turn is active or the session is being deleted. The caller must
// hold s.mu and call releaseSession when done.
func (s *Server) holdSessionLocked(sessionID string) *activeSubmission {
	if s.activeSubmissions[sessionID] != nil || s.deleting[sessionID] {
		return nil
	}
	hold := newActiveSubmission("")
	s.activeSubmissions[sessionID] = hold
	return hold
}

// releaseSession ends a hold taken with holdSessionLocked.
func (s *Server) releaseSession(sessionID string, hold *activeSubmission) {
	s.mu.Lock()
	if s.activeSubmissions[sessionID] == hold {
		delete(s.activeSubmissions, sessionID)
	}
	s.mu.Unlock()
	hold.cancel()
	close(hold.done)
}

func (s *Server) reserveSubmit(w http.ResponseWriter, sessionID, key string, payload any) *activeSubmission {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleting[sessionID] {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this session is being deleted"})
		return nil
	}
	if turn := s.activeSubmissions[sessionID]; turn != nil {
		if key != "" && key == turn.key {
			s.claimSubmit(w, sessionID, key, payload)
		} else {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "another submission is active for this session"})
		}
		return nil
	}
	if !s.claimSubmit(w, sessionID, key, payload) {
		return nil
	}
	turn := newActiveSubmission(key)
	if s.activeSubmissions == nil {
		s.activeSubmissions = make(map[string]*activeSubmission)
	}
	s.activeSubmissions[sessionID] = turn
	return turn
}

func (s *Server) claimSubmit(w http.ResponseWriter, sessionID, key string, payload any) bool {
	if key == "" {
		return true // existing clients may opt out
	}
	if !submissionKey.MatchString(key) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Idempotency-Key"})
		return false
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid submission payload"})
		return false
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(encoded))
	claimed, err := s.store.ClaimSubmission(sessionID, key, digest, os.Getpid(), s.executionEpoch)
	if claimed {
		return true
	}
	if err == nil {
		item, getErr := s.store.GetSubmission(sessionID, key)
		if getErr == nil {
			message := "submission already recorded"
			if item.Digest != digest {
				message = "idempotency key was already used for different input"
			}
			writeJSON(w, http.StatusConflict, map[string]string{"error": message, "status": s.knownSubmitStatus(item.Status, item.Epoch), "key": key})
			return false
		}
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record submission"})
	return false
}

func (s *Server) handleSubmitStatus(w http.ResponseWriter, r *http.Request) {
	sessionID, key := r.PathValue("id"), r.PathValue("key")
	item, err := s.store.GetSubmission(sessionID, key)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "submission not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read submission"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{
		"session_id": item.SessionID, "key": item.Key, "status": s.knownSubmitStatus(item.Status, item.Epoch), "started_at": item.StartedAt,
	})
}

func (s *Server) knownSubmitStatus(status, epoch string) string {
	if status == "accepted" && epoch != s.executionEpoch {
		return "uncertain"
	}
	return status
}
