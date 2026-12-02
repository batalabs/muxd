// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"errors"
	"net/http"
)

// handleSessionPermissions sets or clears a session-only permission override
// ("accept-edits" or ""). The terminal's "Yes, and don't ask again for edits
// in this session" uses it. Unlike POST /api/config with permissions.mode,
// it changes neither config.json nor any other session, and it lasts while
// the worker keeps the session, so a terminal that reconnects keeps it.
func (s *Server) handleSessionPermissions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	ag, err := s.getOrCreateAgent(r.PathValue("id"))
	if errors.Is(err, errSessionNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := ag.SetSessionPermissionMode(req.Mode); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": req.Mode})
}
