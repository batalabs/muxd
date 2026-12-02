// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"net/http"

	"github.com/batalabs/muxd/internal/config"
)

// defaultMobileModels is returned when mobile_models is not set in config.json.
var defaultMobileModels = []config.MobileModel{
	{ID: "claude-sonnet-4-6", Display: "Claude Sonnet 4.6", Provider: "Claude"},
	{ID: "claude-opus-4-6", Display: "Claude Opus 4.6", Provider: "Claude"},
	{ID: "claude-haiku-4-5-20251001", Display: "Claude Haiku 4.5", Provider: "Claude"},
	{ID: "claude-3-7-sonnet-20250219", Display: "Claude Sonnet 3.7", Provider: "Claude"},
	{ID: "claude-3-5-haiku-20241022", Display: "Claude Haiku 3.5", Provider: "Claude"},
	{ID: "gpt-4o", Display: "GPT-4o", Provider: "OpenAI"},
	{ID: "gpt-4o-mini", Display: "GPT-4o mini", Provider: "OpenAI"},
}

func (s *Server) handleMobileConfig(w http.ResponseWriter, r *http.Request) {
	prefs := config.LoadPreferences()
	models := prefs.MobileModels
	if len(models) == 0 {
		models = defaultMobileModels
	}

	resp := map[string]any{"models": models}
	data, err := json.Marshal(resp)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to encode config"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
