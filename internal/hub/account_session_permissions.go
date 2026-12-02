// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/batalabs/muxd/internal/permissions"
)

const msgFullAutoNeedsAdmin = "Only the Hub owner or an admin can turn on full auto on a shared worker. Use accept-edits, or ask an admin."

// allowSessionPermissions checks a buffered session permissions request. A
// member may ask for approvals or auto-approve edits in their own session;
// full auto runs every tool unasked on a shared machine, so it is limited
// to the owner and admins. It restores r.Body for the proxy.
func allowSessionPermissions(w http.ResponseWriter, r *http.Request, member hubDevice) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Could not read the request", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var input struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		http.Error(w, "Invalid permissions request", http.StatusBadRequest)
		return false
	}
	if input.Mode != "" && permissions.NormalizeMode(input.Mode) == permissions.ModeFullAuto && !canAdminister(member.role) {
		http.Error(w, msgFullAutoNeedsAdmin, http.StatusForbidden)
		return false
	}
	return true
}
