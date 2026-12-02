// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
)

// isolateSavedModels gives the test its own profile and a mocked keyring.
func isolateSavedModels(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	t.Setenv("ZAI_API_KEY", "")
	keyring.MockInit()
}

func TestServer_ReloadModel_savedModelKey(t *testing.T) {
	isolateSavedModels(t)
	saved := config.SavedModel{ID: "m1", Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true, KeySaved: true}
	if err := config.SaveSavedModels([]config.SavedModel{saved}); err != nil {
		t.Fatal(err)
	}
	if err := config.SetSavedModelKey("m1", "vault-key"); err != nil {
		t.Fatal(err)
	}
	prefs := config.DefaultPreferences()
	srv := NewServer(nil, "old-key", "old-model", "old-label", nil, &prefs)
	next := config.DefaultPreferences()
	config.ActivateSavedModel(&next, saved)
	if err := srv.ReloadModel(next); err != nil {
		t.Fatal(err)
	}
	if srv.apiKey != "vault-key" {
		t.Fatalf("worker did not adopt the saved model's key")
	}
	if prefs.ZAIAPIKey != "" {
		t.Fatal("credential-store key was copied into the worker's preferences")
	}
}

func TestServer_handleReloadModel(t *testing.T) {
	tests := []struct {
		name       string
		model      string
		wantStatus int
	}{
		{"applies the saved default", "fixture", http.StatusOK},
		{"reports a missing model", "", http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateSavedModels(t)
			disk := config.DefaultPreferences()
			if tt.model != "" {
				disk.Provider, disk.Model = "ollama", tt.model
			}
			if err := config.SavePreferences(disk); err != nil {
				t.Fatal(err)
			}
			prefs := config.DefaultPreferences()
			srv := NewServer(nil, "", "old", "old", nil, &prefs)
			w := httptest.NewRecorder()
			srv.handleReloadModel(w, httptest.NewRequest(http.MethodPost, "/api/model/reload", nil))
			if w.Code != tt.wantStatus {
				t.Fatalf("HTTP %d, want %d: %s", w.Code, tt.wantStatus, w.Body.String())
			}
			if tt.model != "" && srv.modelLabel != tt.model {
				t.Fatalf("model label %q, want %q", srv.modelLabel, tt.model)
			}
		})
	}
}

func TestDaemonClient_ReloadModel(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"succeeds on HTTP 200", http.StatusOK, `{"status":"ok"}`, ""},
		{"returns the worker's reason", http.StatusConflict, `{"error":"no model is configured"}`, "no model is configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/model/reload" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(ts.Close)
			c := NewDaemonClient(0)
			c.SetBaseURL(ts.URL)
			err := c.ReloadModel()
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}
