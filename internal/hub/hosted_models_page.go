// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"errors"
	"io/fs"
	"net/http"

	"github.com/zalando/go-keyring"
)

// hostedProviders are the providers a shared Hub can host, in menu order.
var hostedProviders = []providerOption{
	{ID: "anthropic", Label: "Anthropic"}, {ID: "openai", Label: "OpenAI"}, {ID: "deepinfra", Label: "DeepInfra"},
	{ID: "fireworks", Label: "Fireworks"}, {ID: "grok", Label: "xAI Grok"}, {ID: "mistral", Label: "Mistral"},
	{ID: "zai", Label: "Z.ai"}, {ID: zaiCodingChoice, Label: "Z.ai GLM Coding Plan"},
}

// hostedModelRow is one hosted model as the Models page shows it. KeyStatus
// says whether the Hub holds a key, never the key.
type hostedModelRow struct {
	ID, Label, Provider, ProviderLabel, Upstream, KeyStatus string
}

// hostedModelView is the shared Hub's Models page.
type hostedModelView struct {
	Page, Version string
	Providers     []providerOption
	Models        []hostedModelRow
	Notice        string
	// Warning follows a successful action that needs attention, such as a
	// key the Hub could not check. The page shows it in a warning tone.
	Warning string
}

func hostedProviderLabel(id string) string {
	for _, p := range hostedProviders {
		if p.ID == id {
			return p.Label
		}
	}
	return id
}

func (h *Hub) buildHostedModelView(ctx context.Context, notice string) (hostedModelView, error) {
	models, err := h.hostedModels(ctx)
	if err != nil {
		return hostedModelView{}, err
	}
	view := hostedModelView{Page: "hosted_models", Version: h.version, Providers: hostedProviders, Notice: notice,
		Models: make([]hostedModelRow, 0, len(models))}
	for _, m := range models {
		status := "no key: replace it"
		if h.hostedModelReady(m.ID) {
			status = "key saved on the Hub"
		}
		view.Models = append(view.Models, hostedModelRow{ID: m.ID, Label: m.Label, Provider: m.Provider,
			ProviderLabel: hostedProviderLabel(m.Provider), Upstream: m.Upstream, KeyStatus: status})
	}
	return view, nil
}

var hostedModelNotices = map[string]string{
	"saved":   "Model added. Members choose it with /model in the terminal.",
	"keyed":   "Provider key replaced.",
	"removed": "Model removed.",
}

// hostedModelsPage shows the Models page inside the dashboard, or the plain
// page when the React bundle is not built.
func (h *Hub) hostedModelsPage(w http.ResponseWriter, r *http.Request) {
	notice := ""
	for key, text := range hostedModelNotices {
		if r.URL.Query().Has(key) {
			notice = text
		}
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	if _, err := fs.Stat(staticFS, "static/react/app.js"); err == nil {
		view, err := h.buildHostedModelView(r.Context(), notice)
		if err != nil {
			http.Error(w, "Hosted model list unavailable", http.StatusServiceUnavailable)
			return
		}
		h.renderPage(w, r, "hosted_models", "Models", &templateData{HostedModels: &view})
		return
	}
	models, err := h.hostedModels(r.Context())
	if err != nil {
		http.Error(w, "Hosted model list unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	_ = hostedModelPage.Execute(w, models)
}

// wantsJSON reports whether the request came from the React page's fetch.
func wantsJSON(r *http.Request) bool { return r.Header.Get("Accept") == "application/json" }

// hostedModelDone answers a successful action: the page data for the React
// page, or a redirect back to the page for a plain form post. warning, when
// set, is shown apart from the notice on the React page, in a warning tone.
func (h *Hub) hostedModelDone(w http.ResponseWriter, r *http.Request, done, warning string) {
	if !wantsJSON(r) {
		http.Redirect(w, r, "/access/models?"+done+"=1", http.StatusSeeOther)
		return
	}
	view, err := h.buildHostedModelView(r.Context(), hostedModelNotices[done])
	if err != nil {
		http.Error(w, "Hosted model list unavailable", http.StatusServiceUnavailable)
		return
	}
	view.Warning = warning
	w.Header().Set("Cache-Control", "no-store")
	writeHubJSON(w, http.StatusOK, view)
}

// actionFailed answers a failed dashboard action with a message the React page
// shows in place, or a plain error page.
func actionFailed(w http.ResponseWriter, r *http.Request, status int, message string) {
	if wantsJSON(r) {
		writeHubJSON(w, status, map[string]string{"Error": message})
		return
	}
	http.Error(w, message, status)
}

// deleteHostedModel removes a hosted model, its pending inference grants and
// its provider key. Sessions that used it ask for another model.
func (h *Hub) deleteHostedModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not remove the model")
		return
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM hub_inference_grants WHERE model_id=?", id); err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not remove the model")
		return
	}
	result, err := tx.ExecContext(r.Context(), "DELETE FROM hub_hosted_models WHERE id=?", id)
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not remove the model")
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		actionFailed(w, r, http.StatusNotFound, "That model was already removed")
		return
	}
	if err := tx.Commit(); err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not remove the model")
		return
	}
	if secrets := h.accounts.modelSecrets; secrets != nil {
		if err := secrets.Delete(id); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			h.warnf("removing the key of hosted model %s: %v", id, err)
		}
	}
	h.hostedModelDone(w, r, "removed", "")
}
