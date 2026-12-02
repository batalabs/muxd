// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
)

// newLocalModelHub returns a built-in Hub whose preferences live in a temp home.
func newLocalModelHub(t *testing.T) *Hub {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"ZAI_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
		t.Setenv(key, "")
	}
	h := newTestHub(t)
	h.stopLocal = func() {}
	h.local = true
	h.bindAddr = "127.0.0.1"
	h.port = 4097
	return h
}

func localModelRequest(method, body string) *http.Request {
	return localModelRequestTo(method, "/local/models", body)
}

func localModelRequestTo(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Host = "127.0.0.1:4097"
	r.Header.Set("Origin", "http://127.0.0.1:4097")
	if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return r
}

// postLocalModel submits a Models page form and fails the test unless the
// handler redirects back to the page.
func postLocalModel(t *testing.T, h *Hub, form url.Values) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.saveLocalModel(w, localModelRequest(http.MethodPost, form.Encode()))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("save returned HTTP %d: %s", w.Code, w.Body.String())
	}
	return w.Header().Get("Location")
}

// localModelRows returns the Models page rows for the saved preferences.
func localModelRows(t *testing.T) []localModelRow {
	t.Helper()
	view, err := buildLocalModelView(config.LoadPreferences(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return view.Models
}

func defaultRow(rows []localModelRow) *localModelRow {
	for i := range rows {
		if rows[i].Default {
			return &rows[i]
		}
	}
	return nil
}

func TestHub_SaveLocalModel_zaiCodingPlan(t *testing.T) {
	tests := []struct {
		name       string
		choice     string
		codingPlan bool
	}{
		{"coding plan choice enables the subscription endpoint", zaiCodingChoice, true},
		{"pay-as-you-go choice uses the default endpoint", "zai", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLocalModelHub(t)
			postLocalModel(t, h, url.Values{"provider": {tt.choice}, "model": {"glm-4.6"}, "key": {"fixture-key"}})
			prefs := config.LoadPreferences()
			if prefs.Provider != "zai" || prefs.ZAICodingPlan != tt.codingPlan {
				t.Fatalf("saved provider %q coding plan %v, want zai and %v", prefs.Provider, prefs.ZAICodingPlan, tt.codingPlan)
			}
			if row := defaultRow(localModelRows(t)); row == nil || row.Choice != tt.choice {
				t.Fatalf("default row %+v, want choice %q", row, tt.choice)
			}
		})
	}
}

func TestHub_SaveLocalModel_appliesToRunningWorker(t *testing.T) {
	tests := []struct {
		name        string
		reload      func(config.Preferences) error
		wantRestart bool
	}{
		{"applied without a restart", func(config.Preferences) error { return nil }, false},
		{"asks for a restart when the worker cannot switch", func(config.Preferences) error { return errFixture }, true},
		{"asks for a restart when no worker is registered", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLocalModelHub(t)
			existing := config.DefaultPreferences()
			existing.Provider, existing.Model = "ollama", "fixture"
			if err := config.SavePreferences(existing); err != nil {
				t.Fatal(err)
			}
			var applied string
			if tt.reload != nil {
				h.SetLocalModelReloader(func(p config.Preferences) error {
					applied = p.Model
					return tt.reload(p)
				})
			}
			// Editing the migrated default (same provider model, new URL)
			// applies it, as the single-model form did.
			location := postLocalModel(t, h, url.Values{"provider": {"ollama"}, "model": {"fixture"}, "ollama_url": {"http://127.0.0.1:9"}})
			if got := strings.Contains(location, "restart=1"); got != tt.wantRestart {
				t.Fatalf("redirect %q: restart prompt %v, want %v", location, got, tt.wantRestart)
			}
			if tt.reload != nil && applied != "fixture" {
				t.Fatalf("worker received model %q, want fixture", applied)
			}
			if got := config.LoadPreferences().OllamaURL; got != "http://127.0.0.1:9" {
				t.Fatalf("Ollama URL %q not applied", got)
			}
		})
	}
}

func TestHub_LocalModels_migratesSingleModel(t *testing.T) {
	h := newLocalModelHub(t)
	prefs := config.DefaultPreferences()
	prefs.Provider, prefs.Model, prefs.ZAICodingPlan, prefs.ZAIAPIKey = "zai", "glm-5.3", true, "legacy-key"
	if err := config.SavePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	rows := localModelRows(t)
	if len(rows) != 1 || !rows[0].Default || rows[0].Choice != zaiCodingChoice || rows[0].KeyStatus != "key saved" {
		t.Fatalf("migrated rows %+v", rows)
	}
	// Making the migrated entry default persists it under the same ID.
	w := httptest.NewRecorder()
	r := localModelRequestTo(http.MethodPost, "/local/models/"+rows[0].ID+"/default", "")
	r.SetPathValue("id", rows[0].ID)
	h.setDefaultLocalModel(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
	if again := localModelRows(t); len(again) != 1 || again[0].ID != rows[0].ID {
		t.Fatalf("rows after persisting %+v", again)
	}
}

var errFixture = errors.New("fixture failure")
