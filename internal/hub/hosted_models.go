// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
)

const modelKeyringService = "muxd Hub hosted models"

var errHostedModelExists = errors.New("hosted model already exists")
var errHostedModelCredential = errors.New("hosted model credential store unavailable")

type hostedModelSecrets interface {
	Get(id string) (string, error)
	Set(id, credential string) error
	Delete(id string) error
}

// keyringModelSecrets keeps hosted model keys in the operating system
// credential store, falling back to the private credentials file when there
// is none, as on a headless server running the Hub as a service.
type keyringModelSecrets struct{}

func (keyringModelSecrets) Get(id string) (string, error) {
	return config.GetCredential(modelKeyringService, id)
}

func (keyringModelSecrets) Set(id, credential string) error {
	return config.SetCredential(modelKeyringService, id, credential, nil)
}

func (keyringModelSecrets) Delete(id string) error {
	return config.DeleteCredential(modelKeyringService, id)
}

type hostedModel struct {
	ID, Label, Provider, Upstream string
}

// AccountModel describes a model available for selection on one worker.
type AccountModel struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Source   string `json:"source"`
	Disabled string `json:"disabled,omitempty"`
}

const hostedEngine = "hub-inference"

func (h *Hub) accountListWorkerModels(w http.ResponseWriter, r *http.Request, member hubDevice) {
	node := h.accountWorker(w, r, member)
	if node == nil {
		return
	}
	choices, err := h.accountModelChoices(r.Context(), node)
	if err != nil {
		http.Error(w, "Model list unavailable", http.StatusServiceUnavailable)
		return
	}
	writeHubJSON(w, http.StatusOK, choices)
}

func (h *Hub) accountModelChoices(ctx context.Context, node *Node) ([]AccountModel, error) {
	models, err := h.hostedModels(ctx)
	if err != nil {
		return nil, err
	}
	choices := make([]AccountModel, 0, len(models)+1)
	if node.Model != "" {
		choices = append(choices, AccountModel{ID: node.Model, Label: node.Model, Source: "Worker"})
	}
	for _, model := range models {
		choice := AccountModel{ID: model.ID, Label: model.Label, Source: "Hub"}
		switch {
		case !slices.Contains(node.Engines, hostedEngine):
			choice.Disabled = "Worker needs hosted inference support"
		case !h.hostedModelReady(model.ID):
			choice.Disabled = "Provider key unavailable on Hub"
		}
		choices = append(choices, choice)
	}
	return choices, nil
}

func (h *Hub) hostedModelReady(id string) bool {
	if h.accounts.modelSecrets == nil {
		return false
	}
	key, err := h.accounts.modelSecrets.Get(id)
	return err == nil && key != ""
}

var hostedModelPage = template.Must(template.New("hosted-models").Parse(simplePageHead + `{{define "title"}}Hosted models{{end}}
<div><a class="back-link" href="/">Dashboard</a><h1>Hosted models</h1></div>
<p class="muted">The Hub uses the provider key for inference. Workers use the model through the Hub.</p>
<section class="card">
<h2>Add a hosted model</h2>
<form method="post" action="/access/models">
<div class="field"><label class="field-label" for="model-label">Display name</label>
<input class="input" id="model-label" name="label" required maxlength="120"></div>
<div class="field"><label class="field-label" for="model-provider">Provider</label>
<select class="select" id="model-provider" name="provider" required>
<option value="">Choose a provider</option><option value="anthropic">Anthropic</option><option value="openai">OpenAI</option>
<option value="deepinfra">DeepInfra</option><option value="fireworks">Fireworks</option><option value="grok">xAI Grok</option>
<option value="mistral">Mistral</option><option value="zai">Z.ai</option>
<option value="zai-coding">Z.ai GLM Coding Plan</option></select></div>
<div class="field"><label class="field-label" for="model-upstream">Provider model ID</label>
<input class="input" id="model-upstream" name="model" required maxlength="255"></div>
<div class="field"><label class="field-label" for="model-credential">Provider key</label>
<input class="input" id="model-credential" type="password" name="credential" required maxlength="2048" autocomplete="off"></div>
<button class="btn btn-primary" type="submit">Add model</button></form>
</section>
<section class="card">
<h2>Configured models</h2>
<ul class="list">{{range .}}<li><div><span>{{.Label}}</span> <span class="muted">({{.Provider}} / {{.Upstream}})</span></div>
<form class="inline-form" method="post" action="/access/models/{{.ID}}/credential">
<input class="input" type="password" name="credential" required maxlength="2048" autocomplete="off" aria-label="Replacement provider key" placeholder="Replacement provider key">
<button class="btn btn-sm" type="submit">Replace key</button></form></li>{{else}}<li><span class="muted">No hosted models configured.</span></li>{{end}}</ul>
</section>` + simplePageFoot))

func (h *Hub) hostedModels(ctx context.Context) ([]hostedModel, error) {
	rows, err := h.db.QueryContext(ctx, "SELECT id,label,provider,upstream_model FROM hub_hosted_models ORDER BY label,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	models := make([]hostedModel, 0)
	for rows.Next() {
		var model hostedModel
		if err := rows.Scan(&model.ID, &model.Label, &model.Provider, &model.Upstream); err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return models, rows.Err()
}

func (h *Hub) createHostedModel(w http.ResponseWriter, r *http.Request) {
	credential, ok := modelCredentialForm(w, r)
	if !ok {
		return
	}
	model := hostedModel{
		ID: domain.NewUUID(), Label: strings.TrimSpace(r.PostForm.Get("label")),
		Provider: strings.ToLower(strings.TrimSpace(r.PostForm.Get("provider"))), Upstream: strings.TrimSpace(r.PostForm.Get("model")),
	}
	_, err := hostedUpstream(model.Provider)
	if err != nil || model.Provider == "ollama" || model.Label == "" || len(model.Label) > 120 ||
		model.Upstream == "" || len(model.Upstream) > 255 || strings.ContainsAny(model.Upstream, "\r\n\x00") {
		actionFailed(w, r, http.StatusBadRequest, "Enter a supported hosted provider, model ID, and label")
		return
	}
	check := h.checkModelKey(r.Context(), model.Provider, model.Upstream, credential)
	if check.rejected {
		actionFailed(w, r, http.StatusBadRequest, rejectedKeyMessage)
		return
	}
	switch err := h.saveHostedModel(r.Context(), model, credential); {
	case errors.Is(err, errHostedModelExists):
		actionFailed(w, r, http.StatusConflict, "This provider model is already configured")
	case errors.Is(err, errHostedModelCredential):
		actionFailed(w, r, http.StatusServiceUnavailable, "Unlock the Hub service account's credential store")
	case err != nil:
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not save hosted model")
	default:
		h.hostedModelDone(w, r, "saved", check.warning)
	}
}

func (h *Hub) saveHostedModel(ctx context.Context, model hostedModel, credential string) error {
	secrets := h.accounts.modelSecrets
	if secrets == nil || secrets.Set(model.ID, credential) != nil {
		return errHostedModelCredential
	}
	committed := false
	defer func() {
		if !committed {
			_ = secrets.Delete(model.ID)
		}
	}()
	result, err := h.db.ExecContext(ctx, `INSERT INTO hub_hosted_models(id,label,provider,upstream_model) VALUES (?,?,?,?)
 ON CONFLICT(provider,upstream_model) DO NOTHING`, model.ID, model.Label, model.Provider, model.Upstream)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errHostedModelExists
	}
	committed = true
	return nil
}

func (h *Hub) updateHostedModelCredential(w http.ResponseWriter, r *http.Request) {
	credential, ok := modelCredentialForm(w, r)
	if !ok {
		return
	}
	var id, providerID, upstream string
	err := h.db.QueryRowContext(r.Context(), "SELECT id,provider,upstream_model FROM hub_hosted_models WHERE id=?",
		r.PathValue("id")).Scan(&id, &providerID, &upstream)
	if errors.Is(err, sql.ErrNoRows) {
		actionFailed(w, r, http.StatusNotFound, "That model was removed")
		return
	}
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not find hosted model")
		return
	}
	check := h.checkModelKey(r.Context(), providerID, upstream, credential)
	if check.rejected {
		actionFailed(w, r, http.StatusBadRequest, rejectedKeyMessage)
		return
	}
	if h.accounts.modelSecrets == nil || h.accounts.modelSecrets.Set(id, credential) != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Unlock the Hub service account's credential store")
		return
	}
	h.hostedModelDone(w, r, "keyed", check.warning)
}

func modelCredentialForm(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 12<<10)
	if err := r.ParseForm(); err == nil {
		credential := strings.TrimSpace(r.PostForm.Get("credential"))
		if credential != "" && len(credential) <= 2048 && !strings.ContainsAny(credential, "\r\n\x00") {
			return credential, true
		}
	}
	actionFailed(w, r, http.StatusBadRequest, "Enter a valid provider key")
	return "", false
}
