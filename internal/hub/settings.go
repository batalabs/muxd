// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/batalabs/muxd/internal/config"
)

// ChannelSettings is the subset of preferences returned by the settings API.
// Only shows channel-related fields. API keys and other prefs are managed
// through the TUI /config command.
type ChannelSettings struct {
	SlackBotToken string `json:"slack_bot_token"`
	SlackAppToken string `json:"slack_app_token"`
}

func (h *Hub) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeHubJSON(w, http.StatusOK, h.maskedChannelSettings())
}

var errPrefsNotLoaded = errors.New("preferences not loaded")

// maskedChannelSettings returns the Slack tokens with all but the last four characters hidden.
func (h *Hub) maskedChannelSettings() ChannelSettings {
	h.prefsMu.Lock()
	defer h.prefsMu.Unlock()
	if h.prefs == nil {
		return ChannelSettings{}
	}
	return ChannelSettings{
		SlackBotToken: maskSecret(h.prefs.SlackBotToken),
		SlackAppToken: maskSecret(h.prefs.SlackAppToken),
	}
}

// updateChannelSettings stores each non-empty, unmasked token and saves the
// preferences if anything changed. It reports whether a save happened.
func (h *Hub) updateChannelSettings(req ChannelSettings) (bool, error) {
	h.prefsMu.Lock()
	defer h.prefsMu.Unlock()
	if h.prefs == nil {
		return false, errPrefsNotLoaded
	}
	changed := false
	if req.SlackBotToken != "" && !isMasked(req.SlackBotToken) {
		h.prefs.SlackBotToken = req.SlackBotToken
		changed = true
	}
	if req.SlackAppToken != "" && !isMasked(req.SlackAppToken) {
		h.prefs.SlackAppToken = req.SlackAppToken
		changed = true
	}
	if !changed {
		return false, nil
	}
	if err := config.SavePreferences(*h.prefs); err != nil {
		return false, fmt.Errorf("saving preferences: %w", err)
	}
	return true, nil
}

func (h *Hub) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req ChannelSettings
	if !decodeHubJSON(w, r, maxHubJSONBody, &req) {
		return
	}

	saved, err := h.updateChannelSettings(req)
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if saved {
		h.logf("hub settings updated via API")
	}

	writeHubJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// maskSecret shows only the last 4 characters of a secret.
func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	return "****" + s[len(s)-4:]
}

// isMasked returns true if the value looks like a masked secret.
func isMasked(s string) bool {
	return strings.HasPrefix(s, "****")
}
