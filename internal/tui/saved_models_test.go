// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
)

// savedModelsTerminal returns a local terminal whose worker counts model
// reloads, with two saved Ollama models and the first one as default.
func savedModelsTerminal(t *testing.T, status int) (Model, *atomic.Int32) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	var reloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/model/reload" {
			reloads.Add(1)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"fixture refusal"}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	models := []config.SavedModel{
		{ID: "a", Provider: "ollama", Model: "qwen"},
		{ID: "b", Provider: "ollama", Model: "llama", OllamaURL: "http://127.0.0.1:9"},
	}
	if err := config.SaveSavedModels(models); err != nil {
		t.Fatal(err)
	}
	prefs := config.DefaultPreferences()
	config.ActivateSavedModel(&prefs, models[0])
	if err := config.SavePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	dc := daemon.NewDaemonClient(0)
	dc.SetBaseURL(server.URL)
	return InitialModel(dc, "test", "qwen", "qwen", nil, nil, false, nil, prefs, ""), &reloads
}

func TestModelCommand_offersSavedModels(t *testing.T) {
	m, _ := savedModelsTerminal(t, http.StatusOK)
	next, _ := m.handleSlashCommand("/model")
	m = next.(Model)
	if m.accountPicker == nil || len(m.accountPicker.choices) != 2 {
		t.Fatalf("picker %+v", m.accountPicker)
	}
	view := m.accountPicker.view()
	for _, want := range []string{"qwen · ollama (default)", "llama · ollama (saved)", "built-in worker"} {
		if !strings.Contains(view, want) {
			t.Errorf("picker view lacks %q:\n%s", want, view)
		}
	}
	if m.accountPicker.selection != 0 {
		t.Errorf("selection %d, want the default", m.accountPicker.selection)
	}
}

func TestModelCommand_switchesDefault(t *testing.T) {
	tests := []struct {
		name   string
		status int
		want   string
	}{
		{"worker switches", http.StatusOK, "Switched to llama"},
		{"worker refuses", http.StatusConflict, "could not switch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, reloads := savedModelsTerminal(t, tt.status)
			next, _ := m.handleSlashCommand("/model")
			m = next.(Model)
			next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
			m = next.(Model)
			next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
			m = next.(Model)
			if m.accountPicker != nil || cmd == nil {
				t.Fatal("choosing a saved model did not close the picker and reload the worker")
			}
			prefs := config.LoadPreferences()
			if prefs.Model != "llama" || prefs.OllamaURL != "http://127.0.0.1:9" || m.Prefs.Model != "llama" || m.modelLabel != "llama" {
				t.Fatalf("default not switched: disk %q terminal %q label %q", prefs.Model, m.Prefs.Model, m.modelLabel)
			}
			msg, ok := cmd().(AppendViewMsg)
			if !ok || !strings.Contains(msg.Text, tt.want) {
				t.Fatalf("message %+v, want %q", msg, tt.want)
			}
			if reloads.Load() != 1 {
				t.Fatalf("worker reloaded %d times, want 1", reloads.Load())
			}
		})
	}
}

func TestModelCommand_noSavedModels(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	m := InitialModel(daemon.NewDaemonClient(0), "test", "", "", nil, nil, false, nil, config.DefaultPreferences(), "")
	next, cmd := m.handleSlashCommand("/model")
	if next.(Model).accountPicker != nil || cmd == nil {
		t.Fatal("expected a message, not a picker")
	}
	if msg, ok := cmd().(AppendViewMsg); !ok || !strings.Contains(msg.Text, "muxd dashboard") {
		t.Fatalf("message %+v", msg)
	}
}
