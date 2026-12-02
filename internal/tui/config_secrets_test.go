// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
)

// TestModel_ConfigCommands_maskEverySecretKey covers every key kept in the
// credential store: /config set, /config show and the config picker show it
// masked, config.json never holds it, and /config unset removes it.
func TestModel_ConfigCommands_maskEverySecretKey(t *testing.T) {
	for _, key := range config.SecretKeys() {
		t.Run(key, func(t *testing.T) {
			isolateConfig(t)
			keyring.MockInit()
			t.Cleanup(keyring.MockInit)
			for _, env := range config.ProviderEnvVars {
				t.Setenv(env, "")
			}
			t.Setenv("BRAVE_SEARCH_API_KEY", "")
			secret := "raw-" + strings.ReplaceAll(key, ".", "-") + "-0123456789-wxyz"
			m := newTestModel(t)
			m.Prefs = config.DefaultPreferences()

			updated, cmd := m.handleSlashCommand("/config set " + key + " " + secret)
			m = updated.(Model)
			if got := scrollbackText(t, cmd); strings.Contains(got, secret) || !strings.Contains(got, "****wxyz") {
				t.Errorf("/config set transcript = %q, want the key masked", got)
			}
			_, cmd = m.handleSlashCommand("/config show")
			listed := slices.Contains(config.ValidConfigKeys(), key) // Slack tokens are Hub settings, not listed
			if got := scrollbackText(t, cmd); strings.Contains(got, secret) || (listed && !strings.Contains(got, "****wxyz")) {
				t.Errorf("/config show transcript leaks or hides the key:\n%s", got)
			}
			if view := NewConfigPicker(m.Prefs).View(120); strings.Contains(view, secret) {
				t.Errorf("config picker shows the key:\n%s", view)
			}
			raw, err := os.ReadFile(config.ConfigFilePath())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), secret) {
				t.Fatalf("config.json holds the key:\n%s", raw)
			}

			updated, cmd = m.handleSlashCommand("/config unset " + key)
			m = updated.(Model)
			if got := scrollbackText(t, cmd); !strings.Contains(got, "Unset "+key) {
				t.Errorf("/config unset transcript = %q", got)
			}
			if got := config.StoredSecret(config.LoadPreferences(), key); got != "" {
				t.Errorf("key still saved after unset: %q", got)
			}
		})
	}
}

func TestModel_ConfigUnset_clearsKeyOnWorker(t *testing.T) {
	isolateConfig(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	var got map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/config", func(rw http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"status":"ok","message":"ok"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := daemon.NewDaemonClient(0)
	client.SetBaseURL(srv.URL)

	m := newTestModel(t)
	m.Daemon = client
	m.Prefs = config.DefaultPreferences()
	_, cmd := m.handleSlashCommand("/config unset openai.api_key")
	runCmds(t, cmd)
	if got["key"] != "openai.api_key" || got["value"] != "" {
		t.Fatalf("worker received %v, want openai.api_key cleared", got)
	}
}
