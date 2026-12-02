// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
)

// localModelAction admits a Models page change: only on the built-in Hub,
// from the loopback origin the CLI opened. Browsers always send Origin on
// POST, so a cross-site form or fetch is refused.
func (h *Hub) localModelAction(w http.ResponseWriter, r *http.Request) bool {
	if h.stopLocal == nil || !h.localDashboardRequest(r) {
		http.NotFound(w, r)
		return false
	}
	if r.Header.Get("Origin") != "http://"+r.Host {
		http.Error(w, "Invalid Hub request origin", http.StatusForbidden)
		return false
	}
	return true
}

// saveLocalModel adds a model, or edits the one named by the "id" field. A
// form without an id that names an already saved provider model updates it,
// as the single-model form did. The first model becomes the default.
func (h *Hub) saveLocalModel(w http.ResponseWriter, r *http.Request) {
	if !h.localModelAction(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid model configuration", http.StatusBadRequest)
		return
	}
	entry, key, msg := parseLocalModelForm(r.PostForm)
	if msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	h.workerOpsMu.Lock()
	defer h.workerOpsMu.Unlock()
	prefs := config.LoadPreferences()
	models, err := config.LoadSavedModels(prefs)
	if err != nil {
		http.Error(w, "Saved models unavailable", http.StatusServiceUnavailable)
		return
	}
	index := slices.IndexFunc(models, func(m config.SavedModel) bool { return m.Same(entry) })
	if id := strings.TrimSpace(r.PostForm.Get("id")); id != "" {
		at := slices.IndexFunc(models, func(m config.SavedModel) bool { return m.ID == id })
		if at < 0 {
			http.NotFound(w, r)
			return
		}
		if index >= 0 && index != at {
			http.Error(w, "This provider model is already saved", http.StatusConflict)
			return
		}
		index = at
	}
	wasDefault := false
	if index >= 0 {
		old := models[index]
		entry.ID, wasDefault = old.ID, old.Active(prefs)
		// A key saved for a different provider or endpoint does not carry over.
		entry.KeySaved = old.KeySaved && old.Provider == entry.Provider && old.ZAICodingPlan == entry.ZAICodingPlan
		if old.KeySaved && !entry.KeySaved {
			if err := config.DeleteSavedModelKey(old.ID); err != nil {
				fmt.Fprintf(os.Stderr, "removing the previous model key: %v\n", err)
			}
		}
		if entry.Provider == "ollama" && entry.OllamaURL == "" {
			entry.OllamaURL = old.OllamaURL
		}
	} else {
		entry.ID = config.NewSavedModelID()
	}
	if key != "" {
		if err := config.SetSavedModelKey(entry.ID, key); err != nil {
			http.Error(w, "Could not save the API key in the credential store", http.StatusServiceUnavailable)
			return
		}
		entry.KeySaved = true
	} else if _, err := config.SavedModelAPIKey(prefs, entry); err != nil {
		if _, err := config.LoadProviderAPIKey(prefs, entry.Provider); err != nil {
			http.Error(w, "Enter an API key for this provider", http.StatusBadRequest)
			return
		}
	}
	makeDefault := wasDefault || prefs.Model == "" || len(models) == 0
	if index >= 0 {
		models[index] = entry
	} else {
		models = append(models, entry)
	}
	if err := config.SaveSavedModels(models); err != nil {
		http.Error(w, "Could not save the model", http.StatusServiceUnavailable)
		return
	}
	query := url.Values{"saved": {"1"}}
	if makeDefault && !h.activateLocalModel(w, prefs, entry, query) {
		return
	}
	h.localModelDone(w, r, query)
}

// parseLocalModelForm validates the provider fields of a Models page form.
// It returns a user-facing message when they are invalid.
func parseLocalModelForm(form url.Values) (entry config.SavedModel, key, msg string) {
	name := strings.TrimSpace(form.Get("provider"))
	entry.ZAICodingPlan = name == zaiCodingChoice
	if entry.ZAICodingPlan {
		name = "zai"
	}
	model := strings.TrimSpace(form.Get("model"))
	if _, err := provider.GetProvider(name); err != nil || model == "" || len(model) > 255 || strings.ContainsAny(model, "\r\n\x00") {
		return entry, "", "Choose a supported provider and model ID"
	}
	if resolved, modelID := provider.ResolveProviderAndModel(model, name); resolved != name || modelID == "" {
		return entry, "", "Model ID must match the selected provider"
	}
	entry.Provider, entry.Model = name, model
	if name == "ollama" {
		if endpoint := strings.TrimSpace(form.Get("ollama_url")); endpoint != "" {
			u, err := url.Parse(endpoint)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return entry, "", "Enter a valid Ollama URL"
			}
			entry.OllamaURL = endpoint
		}
		return entry, "", ""
	}
	key = strings.TrimSpace(form.Get("key"))
	if len(key) > 2048 || strings.ContainsAny(key, "\r\n\x00") {
		return entry, "", "Invalid provider key"
	}
	return entry, key, ""
}

// setDefaultLocalModel makes a saved model the worker's model.
func (h *Hub) setDefaultLocalModel(w http.ResponseWriter, r *http.Request) {
	if !h.localModelAction(w, r) {
		return
	}
	h.workerOpsMu.Lock()
	defer h.workerOpsMu.Unlock()
	prefs := config.LoadPreferences()
	models, err := config.LoadSavedModels(prefs)
	if err != nil {
		http.Error(w, "Saved models unavailable", http.StatusServiceUnavailable)
		return
	}
	at := slices.IndexFunc(models, func(m config.SavedModel) bool { return m.ID == r.PathValue("id") })
	if at < 0 {
		http.NotFound(w, r)
		return
	}
	// Persist a migrated list so the entry keeps its ID.
	if err := config.SaveSavedModels(models); err != nil {
		http.Error(w, "Could not save the model list", http.StatusServiceUnavailable)
		return
	}
	query := url.Values{"default": {"1"}}
	if h.activateLocalModel(w, prefs, models[at], query) {
		h.localModelDone(w, r, query)
	}
}

// removeLocalModel deletes a saved model and its key. Removing the default
// promotes the first remaining model, or leaves the worker without one.
func (h *Hub) removeLocalModel(w http.ResponseWriter, r *http.Request) {
	if !h.localModelAction(w, r) {
		return
	}
	h.workerOpsMu.Lock()
	defer h.workerOpsMu.Unlock()
	prefs := config.LoadPreferences()
	models, err := config.LoadSavedModels(prefs)
	if err != nil {
		http.Error(w, "Saved models unavailable", http.StatusServiceUnavailable)
		return
	}
	at := slices.IndexFunc(models, func(m config.SavedModel) bool { return m.ID == r.PathValue("id") })
	if at < 0 {
		http.NotFound(w, r)
		return
	}
	removed := models[at]
	models = slices.Delete(models, at, at+1)
	if err := config.SaveSavedModels(models); err != nil {
		http.Error(w, "Could not save the model list", http.StatusServiceUnavailable)
		return
	}
	if removed.KeySaved {
		if err := config.DeleteSavedModelKey(removed.ID); err != nil {
			fmt.Fprintf(os.Stderr, "removing the model key: %v\n", err)
		}
	}
	query := url.Values{"removed": {"1"}}
	switch {
	case !removed.Active(prefs):
	case len(models) > 0:
		if !h.activateLocalModel(w, prefs, models[0], query) {
			return
		}
	default:
		// The running worker keeps its model until muxd stops; the next start
		// asks for a model again.
		prefs.Provider, prefs.Model = "", ""
		if err := config.SavePreferences(prefs); err != nil {
			http.Error(w, "Could not save the model", http.StatusServiceUnavailable)
			return
		}
	}
	h.localModelDone(w, r, query)
}

// activateLocalModel writes m as the worker's model and asks the running
// worker to switch, recording the outcome in query. It reports false after
// writing an error response.
func (h *Hub) activateLocalModel(w http.ResponseWriter, prefs config.Preferences, m config.SavedModel, query url.Values) bool {
	hadModel := prefs.Model != ""
	config.ActivateSavedModel(&prefs, m)
	if err := config.SavePreferences(prefs); err != nil {
		http.Error(w, "Could not save the model", http.StatusServiceUnavailable)
		return false
	}
	if hadModel {
		if h.applyLocalModel(prefs) {
			query.Set("applied", "1")
		} else {
			query.Set("restart", "1")
		}
	}
	return true
}

// localModelDone answers a Models page action: the page data for the React
// page's fetch, or a redirect back to the page for a form post.
func (h *Hub) localModelDone(w http.ResponseWriter, r *http.Request, query url.Values) {
	if r.Header.Get("Accept") == "application/json" {
		view, err := buildLocalModelView(config.LoadPreferences(), query)
		if err != nil {
			http.Error(w, "Saved models unavailable", http.StatusServiceUnavailable)
			return
		}
		view.Page, view.Version = "local_models", h.version
		w.Header().Set("Cache-Control", "no-store")
		writeHubJSON(w, http.StatusOK, view)
		return
	}
	http.Redirect(w, r, "/local/models?"+localModelQuery(query), http.StatusSeeOther)
}

// localModelQuery keeps the action flag first, so the plain save redirect
// stays /local/models?saved=1 as before.
func localModelQuery(query url.Values) string {
	var parts []string
	for _, key := range []string{"saved", "default", "removed", "applied", "restart"} {
		if query.Has(key) {
			parts = append(parts, key+"=1")
		}
	}
	return strings.Join(parts, "&")
}
