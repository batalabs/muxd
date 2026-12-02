// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"net/http"
)

// handleSuggest returns one suggested next prompt for a session, from a
// short, capped side request to the title model. It is separate from the
// turn stream so it never delays the end of a turn or blocks the next
// submission; an empty suggestion is a normal answer.
func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	ag, err := s.getOrCreateAgent(r.PathValue("id"))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errSessionNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	suggestion, err := ag.SuggestFollowUp(r.Context())
	if err != nil {
		s.warnf("suggest session=%s: %v", r.PathValue("id"), err)
		suggestion = ""
	}
	writeJSON(w, http.StatusOK, map[string]string{"suggestion": suggestion})
}
