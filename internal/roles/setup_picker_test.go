// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"reflect"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	tea "github.com/charmbracelet/bubbletea"
)

func TestSetupPickerSelectsMultipleOptions(t *testing.T) {
	picker := setupPicker{
		options:  []setupOption{{id: "codex"}, {id: "openai"}, {id: "ollama"}},
		multiple: true,
		selected: make(map[string]bool),
	}
	for _, key := range []tea.KeyType{tea.KeySpace, tea.KeyDown, tea.KeyDown, tea.KeySpace, tea.KeyEnter} {
		updated, _ := picker.Update(tea.KeyMsg{Type: key})
		picker = updated.(setupPicker)
	}
	if !picker.confirmed || !reflect.DeepEqual(picker.result(), []string{"codex", "ollama"}) {
		t.Fatalf("selected %v", picker.result())
	}
}

func TestSetupDefaultPreservesConfiguredProviders(t *testing.T) {
	prefs := config.Preferences{Provider: "openai", Model: "gpt-fixture", OpenAIAPIKey: "fixture"}
	prefs.LocalModels = localSetupModels(prefs)
	prefs.LocalModels["ollama"] = "local-fixture"
	setLocalSetupDefault(&prefs, "ollama")
	if prefs.Provider != "ollama" || prefs.Model != "local-fixture" {
		t.Fatal("Ollama was not selected as the active default")
	}
	setLocalSetupDefault(&prefs, "openai")
	if prefs.Provider != "openai" || prefs.LocalModels["ollama"] != "local-fixture" || config.StoredSecret(prefs, "openai.api_key") != "fixture" {
		t.Fatal("switching defaults did not preserve prior configuration")
	}
}
