// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/provider"
)

// savedModelsWorkerID marks the model picker opened for the local worker's
// saved models rather than a Hub worker's models.
const savedModelsWorkerID = "local-saved-models"

// openSavedModels opens the model picker on the models saved on the built-in
// Hub's Models page. Choosing one makes it the default, the same as "Make
// default" on that page, so the worker and every open terminal switch.
func (m Model) openSavedModels() (tea.Model, tea.Cmd) {
	if m.streaming || m.turnActive {
		return m, PrintToScrollback(m.renderError("Wait for the active turn before switching models."))
	}
	prefs := config.LoadPreferences()
	models, err := config.LoadSavedModels(prefs)
	if err != nil {
		return m, PrintToScrollback(m.renderError("Could not read the saved models: " + err.Error()))
	}
	if len(models) == 0 {
		return m, PrintToScrollback(m.renderError("No saved models. Run muxd dashboard and add one under Models."))
	}
	picker := &accountModelPicker{worker: &hub.Node{ID: savedModelsWorkerID, Name: "the built-in worker"}}
	for i, sm := range models {
		choice := hub.AccountModel{ID: sm.ID, Label: savedModelLabel(sm), Source: "saved"}
		if sm.Active(prefs) {
			choice.Source, picker.selection = "default", i
		}
		picker.choices = append(picker.choices, choice)
	}
	m.accountPicker = picker
	return m, nil
}

// savedModelLabel names a saved model in the picker.
func savedModelLabel(sm config.SavedModel) string {
	name := sm.Provider
	if sm.Provider == "zai" && sm.ZAICodingPlan {
		name = "zai coding plan"
	}
	return sm.Model + " · " + name
}

// switchSavedModel makes the saved model id the default in the preferences
// file and asks the worker to apply it to its open sessions.
func (m Model) switchSavedModel(id string) (tea.Model, tea.Cmd) {
	m.accountPicker = nil
	prefs := config.LoadPreferences()
	models, err := config.LoadSavedModels(prefs)
	if err != nil {
		return m, PrintToScrollback(m.renderError("Could not read the saved models: " + err.Error()))
	}
	var sm *config.SavedModel
	for i := range models {
		if models[i].ID == id {
			sm = &models[i]
		}
	}
	if sm == nil {
		return m, PrintToScrollback(m.renderError("That model is no longer saved. Run /model again."))
	}
	if sm.Active(prefs) {
		return m, nil
	}
	// Persist a migrated list so later Hub edits keep the same entry.
	if err := config.SaveSavedModels(models); err != nil {
		return m, PrintToScrollback(m.renderError("Could not save the model list: " + err.Error()))
	}
	config.ActivateSavedModel(&prefs, *sm)
	if err := config.SavePreferences(prefs); err != nil {
		return m, PrintToScrollback(m.renderError("Could not save the default model: " + err.Error()))
	}
	// Keep the terminal's own copy in step, so it cannot write the old
	// model back when it saves other preferences.
	m.Prefs.Provider, m.Prefs.Model, m.Prefs.ZAICodingPlan = prefs.Provider, prefs.Model, prefs.ZAICodingPlan
	m.Prefs.OllamaURL, m.Prefs.LocalModels = prefs.OllamaURL, prefs.LocalModels
	provider.SetOllamaBaseURL(prefs.OllamaURL)
	provider.SetZAICodingPlan(prefs.ZAICodingPlan)
	name, modelID := provider.ResolveProviderAndModel(sm.Model, sm.Provider)
	if p, err := provider.GetProvider(name); err == nil {
		m.Provider = p
	}
	if key, err := config.LoadProviderAPIKey(prefs, name); err == nil {
		m.APIKey = key
	}
	m.modelLabel, m.modelID = sm.Model, modelID

	label := savedModelLabel(*sm)
	d := m.Daemon
	fail := m.renderError
	done := WelcomeStyle.Render(fmt.Sprintf("Switched to %s. It is now the default model for the built-in worker.", label))
	return m, func() tea.Msg {
		if d != nil {
			if err := d.ReloadModel(); err != nil {
				return AppendViewMsg{Text: fail("Saved " + label + " as the default, but the worker could not switch: " + err.Error() + ". Run muxd stop and reopen muxd.")}
			}
		}
		return AppendViewMsg{Text: done}
	}
}
