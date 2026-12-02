// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
)

// handleGetConfig returns the worker's preferences with every credential
// masked. Keys live in the credential store, not in the preferences JSON, so
// they are added back masked under their config.json names: clients only need
// to know whether a key is set; new values are written through POST /api/config.
func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	view := struct {
		config.Preferences
		config.SecretFields
	}{s.prefs.Masked(), s.prefs.MaskedSecrets()}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSetConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	s.mu.Lock()
	if err := s.prefs.Set(req.Key, req.Value); err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := config.SavePreferences(*s.prefs); err != nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.applyConfigLocked(req.Key, req.Value)
	display := s.prefs.Get(req.Key)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": fmt.Sprintf("Set %s = %s", req.Key, display),
	})
}

func (s *Server) handleMCPTools(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	mgr := s.mcpManager
	s.mu.Unlock()
	if mgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"tools":    []string{},
			"statuses": map[string]string{},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tools":    mgr.ToolNames(),
		"statuses": mgr.ServerStatuses(),
	})
}

// applyConfigLocked propagates a saved preference to the server and its live
// agents. The caller must hold s.mu.
func (s *Server) applyConfigLocked(key, value string) {
	providerName := ""
	if s.provider != nil {
		providerName = s.provider.Name()
	}
	switch {
	case strings.HasSuffix(key, ".api_key") && key != "brave.api_key" && key != "textbelt.api_key":
		s.applyProviderKeyLocked(strings.TrimSuffix(key, ".api_key"), providerName)
	case key == "ollama.url":
		provider.SetOllamaBaseURL(value)
	case key == "zai.coding_plan":
		b, _ := config.ParseBoolish(value)
		provider.SetZAICodingPlan(b)
	}
	for _, ag := range s.agents {
		switch key {
		case "brave.api_key":
			ag.SetBraveAPIKey(config.SecretValue(*s.prefs, key))
		case "textbelt.api_key":
			ag.SetTextbeltAPIKey(config.SecretValue(*s.prefs, key))
		case "tools.disabled", "tools.ask_user":
			ag.SetDisabledTools(s.prefs.DisabledToolsSet())
		case "permissions.mode":
			ag.SetPreferences(*s.prefs)
		case "model.compact":
			_, id := provider.ResolveProviderAndModel(value, providerName)
			ag.SetModelCompact(id)
		case "model.title":
			_, id := provider.ResolveProviderAndModel(value, providerName)
			ag.SetModelTitle(id)
		case "model.tags":
			_, id := provider.ResolveProviderAndModel(value, providerName)
			ag.SetModelTags(id)
		}
	}
}

// applyProviderKeyLocked adopts a changed API key when it belongs to the
// active native provider. Hosted sessions keep their Hub-issued credentials.
func (s *Server) applyProviderKeyLocked(provName, activeProvider string) {
	if activeProvider == "" || activeProvider != provName {
		return
	}
	key, err := config.LoadProviderAPIKey(*s.prefs, provName)
	if err != nil {
		return
	}
	s.apiKey = key
	for _, ag := range s.agents {
		if _, hosted := provider.HostedModelID(ag.Session().Model); !hosted {
			ag.SetProvider(s.provider, key)
		}
	}
}
