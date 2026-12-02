// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
)

// resetKeyStore gives the test an empty mocked keyring and clears key
// environment variables, so the developer's own keys never leak in.
func resetKeyStore(t *testing.T) {
	t.Helper()
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	for _, env := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "ZAI_API_KEY", "XAI_API_KEY", "MISTRAL_API_KEY", "GOOGLE_API_KEY", "FIREWORKS_API_KEY", "DEEPINFRA_API_KEY", "BRAVE_SEARCH_API_KEY"} {
		t.Setenv(env, "")
	}
}

func postConfig(t *testing.T, srv *Server, mux *http.ServeMux, key, value string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"key": key, "value": value})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, newAuthedRequest(srv, http.MethodPost, "/api/config", bytes.NewReader(body)))
	return w
}

func readConfigJSON(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(config.ConfigFilePath())
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHandleSetConfig_keysNeverReachConfigJSON(t *testing.T) {
	for _, key := range config.SecretKeys() {
		t.Run(key, func(t *testing.T) {
			resetKeyStore(t)
			srv, _ := newTestServer(t)
			mux := http.NewServeMux()
			srv.registerRoutes(mux)
			value := "plain-" + strings.ReplaceAll(key, ".", "-") + "-wxyz"

			w := postConfig(t, srv, mux, key, value)
			if w.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), value) {
				t.Errorf("response leaks the key: %s", w.Body.String())
			}
			if raw := readConfigJSON(t); strings.Contains(raw, value) {
				t.Fatalf("config.json holds the key:\n%s", raw)
			}
			// A later save of an unrelated setting must not write it either.
			if w := postConfig(t, srv, mux, "footer.cost", "false"); w.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
			}
			if raw := readConfigJSON(t); strings.Contains(raw, value) {
				t.Fatalf("config.json holds the key after another save:\n%s", raw)
			}
			if got, err := config.GetCredential(config.SecretService, key); err != nil || got != value {
				t.Fatalf("credential store = %q, %v; want %q", got, err, value)
			}

			gw := httptest.NewRecorder()
			mux.ServeHTTP(gw, newAuthedRequest(srv, http.MethodGet, "/api/config", nil))
			if strings.Contains(gw.Body.String(), value) {
				t.Errorf("GET /api/config leaks the key")
			}
		})
	}
}

func TestHandleSetConfig_credentialStoreFailure(t *testing.T) {
	resetKeyStore(t)
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	keyring.MockInitWithError(errors.New("keyring offline"))
	path, err := config.CredentialFilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path, 0o700); err != nil { // the fallback file cannot be written either
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })

	w := postConfig(t, srv, mux, "openai.api_key", "sk-refused-wxyz")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("HTTP %d, want 400: %s", w.Code, w.Body.String())
	}
	if raw, err := os.ReadFile(config.ConfigFilePath()); err == nil && strings.Contains(string(raw), "sk-refused-wxyz") {
		t.Fatalf("config.json holds the refused key:\n%s", raw)
	}
	if got := config.StoredSecret(*srv.prefs, "openai.api_key"); got != "" {
		t.Errorf("worker kept the refused key in memory: %q", got)
	}
}

func TestHandleGetConfig_reportsStoredKeysMasked(t *testing.T) {
	resetKeyStore(t)
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	if w := postConfig(t, srv, mux, "deepinfra.api_key", "deepinfra-secret-wxyz"); w.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, newAuthedRequest(srv, http.MethodGet, "/api/config", nil))
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["deepinfra_api_key"] != "****wxyz" {
		t.Errorf("deepinfra_api_key = %v, want ****wxyz", got["deepinfra_api_key"])
	}
}
