// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
)

// ReloadModel switches the worker to the model saved in prefs and moves open,
// non-hosted sessions onto it. The built-in Hub calls it after its Models page
// saves, so a model change applies without restarting muxd.
func (s *Server) ReloadModel(prefs config.Preferences) error {
	if prefs.Model == "" {
		return errors.New("no model is configured")
	}
	name, modelID := provider.ResolveProviderAndModel(prefs.Model, prefs.Provider)
	next, err := provider.GetProvider(name)
	if err != nil {
		return fmt.Errorf("loading provider %s: %w", name, err)
	}
	key, err := config.LoadProviderAPIKey(prefs, name)
	if err != nil && name != "ollama" {
		return fmt.Errorf("loading %s API key: %w", name, err)
	}

	s.mu.Lock()
	if s.hostedProvider != nil {
		s.mu.Unlock()
		return errors.New("a paired worker uses the models its Hub provides")
	}
	provider.SetOllamaBaseURL(prefs.OllamaURL)
	provider.SetZAICodingPlan(prefs.ZAICodingPlan)
	s.provider, s.modelID, s.modelLabel, s.apiKey = next, modelID, prefs.Model, key
	if s.prefs != nil {
		s.prefs.Model, s.prefs.Provider = prefs.Model, prefs.Provider
		s.prefs.OllamaURL, s.prefs.ZAICodingPlan = prefs.OllamaURL, prefs.ZAICodingPlan
		// Only a provider-wide key that prefs already hold is copied, in
		// memory. A saved model's own key must stay out of s.prefs, or a
		// later save would turn it into the provider-wide key. Keys never
		// reach config.json: SavePreferences keeps them in the credential
		// store.
		if config.PrefsProviderKey(prefs, name) != "" {
			s.prefs.CopySecret(prefs, name+".api_key")
		}
	}
	live := make([]*agent.Service, 0, len(s.agents))
	for _, ag := range s.agents {
		live = append(live, ag)
	}
	s.mu.Unlock()

	for _, ag := range live {
		if _, hosted := provider.HostedModelID(ag.Session().Model); hosted {
			continue
		}
		ag.SetProvider(next, key)
		ag.SetModel(prefs.Model, modelID)
	}
	return nil
}

// handleReloadModel applies the model saved in config.json. A terminal calls
// it after switching the default saved model with /model.
func (s *Server) handleReloadModel(w http.ResponseWriter, r *http.Request) {
	if err := s.ReloadModel(config.LoadPreferences()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
