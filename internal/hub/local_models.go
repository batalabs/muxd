// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/batalabs/muxd/internal/config"
)

// localModelPage is the Models page when the React bundle is not embedded.
// It needs no script: each action is its own form, and <details> stands in
// for the edit drawer and the remove confirmation.
var localModelPage = template.Must(template.New("local-model").Parse(simplePageHead + `{{define "title"}}Models{{end}}
<div><a class="back-link" href="/">Dashboard</a><h1>Models</h1></div>
<p class="muted">Models the built-in worker on this computer can use. The default one runs new and open sessions.</p>
{{if .Notice}}<p class="notification notification-success" role="status"><span>{{.Notice}}</span></p>{{end}}
{{if .Active}}<p class="notification" role="status"><span>The worker uses {{.Active}}, which is not in this list. Add it to keep it.</span></p>{{end}}
<section class="card">
<h2>Saved models</h2>
<ul class="list">{{range .Models}}<li><div><span>{{.Model}}</span> <span class="muted">{{.ProviderLabel}} · {{.KeyStatus}}</span>{{if .Default}} <span class="badge">Default</span>{{end}}</div>
<div class="inline-form">
{{if not .Default}}<form method="post" action="/local/models/{{.ID}}/default"><button class="btn btn-sm" type="submit">Make default</button></form>{{end}}
<details><summary class="btn btn-sm">Edit</summary>
<form method="post" action="/local/models"><input type="hidden" name="id" value="{{.ID}}">
<div class="field"><label class="field-label" for="provider-{{.ID}}">Provider</label>
<select id="provider-{{.ID}}" name="provider" class="select" required>{{$choice := .Choice}}{{range $.Providers}}<option value="{{.ID}}" {{if eq .ID $choice}}selected{{end}}>{{.Label}}</option>{{end}}</select></div>
<div class="field"><label class="field-label" for="model-{{.ID}}">Model ID</label><input id="model-{{.ID}}" name="model" class="input" value="{{.Model}}" maxlength="255" required></div>
<div class="field"><label class="field-label" for="key-{{.ID}}">API key</label><input id="key-{{.ID}}" name="key" type="password" class="input" maxlength="2048" autocomplete="off" placeholder="Leave blank to keep the saved key"></div>
<div class="field"><label class="field-label" for="url-{{.ID}}">Ollama URL</label><input id="url-{{.ID}}" name="ollama_url" type="url" class="input" value="{{.OllamaURL}}" placeholder="http://localhost:11434"></div>
<button class="btn btn-primary btn-sm" type="submit">Save changes</button></form></details>
<details><summary class="btn btn-sm">Remove</summary>
<form method="post" action="/local/models/{{.ID}}/delete"><button class="btn btn-sm btn-danger" type="submit">Remove {{.Model}}</button></form></details>
</div></li>{{else}}<li><span class="muted">No models yet. Add one below; the first model becomes the default.</span></li>{{end}}</ul>
</section>
<section class="card">
<h2>Add a model</h2>
<form method="post" action="/local/models">
<div class="field"><label class="field-label" for="provider">Provider</label>
<select id="provider" name="provider" class="select" required>
<option value="">Choose a provider</option>
{{range .Providers}}<option value="{{.ID}}">{{.Label}}</option>{{end}}</select></div>
<div class="field"><label class="field-label" for="model">Model ID</label>
<input id="model" name="model" class="input" maxlength="255" required></div>
<div class="field"><label class="field-label" for="key">API key</label>
<input id="key" name="key" type="password" class="input" maxlength="2048" autocomplete="off"></div>
<div class="field"><label class="field-label" for="ollama-url">Ollama URL</label>
<input id="ollama-url" name="ollama_url" type="url" class="input" placeholder="http://localhost:11434"></div>
<button class="btn btn-primary" type="submit">Add model</button>
</form>
</section>` + simplePageFoot))

var providerLabels = map[string]string{
	"ollama": "Ollama (local)", "openai": "OpenAI", "anthropic": "Anthropic", "deepinfra": "DeepInfra",
	"fireworks": "Fireworks", "grok": "xAI Grok", "mistral": "Mistral", "zai": "Z.ai (pay as you go)",
	zaiCodingChoice: "Z.ai GLM Coding Plan (subscription)",
}

// zaiCodingChoice is the Models page option for a Z.ai Coding Plan key. It is
// saved as provider "zai" with the Coding Plan endpoint enabled.
const zaiCodingChoice = "zai-coding"

// savedModelChoice returns the Models page provider option for m.
func savedModelChoice(m config.SavedModel) string {
	if m.Provider == "zai" && m.ZAICodingPlan {
		return zaiCodingChoice
	}
	return m.Provider
}

func providerLabel(id string) string {
	if label, ok := providerLabels[id]; ok {
		return label
	}
	return id
}

// localModelView is the Models page's data. It never carries an API key,
// only whether one is available.
type localModelView struct {
	Page, Version string
	Providers     []providerOption
	Models        []localModelRow
	// Active names the worker's model when it is not in the list, e.g. after
	// /config set model in a terminal.
	Active string
	// Notice reports the last action; Applied and Restart say whether the
	// running worker switched without a restart.
	Notice           string
	Saved, Removed   bool
	Defaulted        bool
	Applied, Restart bool
}

type localModelRow struct {
	ID, Choice, ProviderLabel, Model, OllamaURL, KeyStatus string
	Default                                                bool
}

type providerOption struct{ ID, Label string }

var localProviders = []string{"ollama", "openai", "anthropic", "deepinfra", "fireworks", "grok", "mistral", "zai", zaiCodingChoice}

// buildLocalModelView lists the saved models for prefs. query carries the
// result flags of the action that redirected here.
func buildLocalModelView(prefs config.Preferences, query url.Values) (localModelView, error) {
	models, err := config.LoadSavedModels(prefs)
	if err != nil {
		return localModelView{}, err
	}
	view := localModelView{
		Models: make([]localModelRow, 0, len(models)),
		Saved:  query.Has("saved"), Removed: query.Has("removed"), Defaulted: query.Has("default"),
		Applied: query.Has("applied"), Restart: query.Has("restart"),
	}
	for _, id := range localProviders {
		view.Providers = append(view.Providers, providerOption{ID: id, Label: providerLabel(id)})
	}
	listed := false
	for _, m := range models {
		row := localModelRow{
			ID: m.ID, Choice: savedModelChoice(m), ProviderLabel: providerLabel(savedModelChoice(m)),
			Model: m.Model, OllamaURL: m.OllamaURL, KeyStatus: savedModelKeyStatus(prefs, m), Default: m.Active(prefs),
		}
		listed = listed || row.Default
		view.Models = append(view.Models, row)
	}
	if !listed && prefs.Model != "" && prefs.Provider != "" {
		view.Active = prefs.Model + " (" + providerLabel(prefs.Provider) + ")"
	}
	view.Notice = localModelNotice(view, len(models) == 0)
	return view, nil
}

// localModelNotice describes the action that redirected to the page.
func localModelNotice(view localModelView, empty bool) string {
	var did string
	switch {
	case view.Saved:
		did = "Model saved."
	case view.Defaulted:
		did = "Default model changed."
	case view.Removed && empty:
		return "Model removed. Add a model to use the built-in worker."
	case view.Removed:
		did = "Model removed."
	default:
		return ""
	}
	switch {
	case view.Applied:
		return did + " Open terminals use the default from their next message."
	case view.Restart:
		return did + " Run muxd stop and reopen muxd to apply it."
	case view.Saved:
		return did + " Run muxd in your terminal to start a session."
	}
	return did
}

// savedModelKeyStatus says where m's key comes from, never the key itself.
func savedModelKeyStatus(prefs config.Preferences, m config.SavedModel) string {
	if m.Provider == "ollama" {
		if m.OllamaURL != "" {
			return "runs on " + m.OllamaURL
		}
		return "runs on this computer"
	}
	if envVar, ok := config.ProviderEnvVars[m.Provider]; ok && strings.TrimSpace(os.Getenv(envVar)) != "" {
		return "key from " + envVar
	}
	if _, err := config.SavedModelAPIKey(prefs, m); err == nil {
		return "key saved"
	}
	if _, err := config.LoadProviderAPIKey(prefs, m.Provider); err == nil {
		return "uses another saved key"
	}
	return "no key"
}

func (h *Hub) localModelsPage(w http.ResponseWriter, r *http.Request) {
	if h.stopLocal == nil || !h.localDashboardRequest(r) {
		http.NotFound(w, r)
		return
	}
	view, err := buildLocalModelView(config.LoadPreferences(), r.URL.Query())
	if err != nil {
		http.Error(w, "Saved models unavailable", http.StatusServiceUnavailable)
		return
	}
	// Chrome omits the Origin header on form posts from no-referrer pages, and
	// the Models page's actions require it.
	w.Header().Set("Referrer-Policy", "same-origin")
	if _, err := fs.Stat(staticFS, "static/react/app.js"); err == nil {
		h.renderPage(w, r, "local_models", "Models", &templateData{LocalModel: &view})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	_ = localModelPage.Execute(w, view)
}
