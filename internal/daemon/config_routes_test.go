// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"

	_ "modernc.org/sqlite"
)

func TestConfigEndpoints(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	t.Run("get config", func(t *testing.T) {
		req := newAuthedRequest(srv, "GET", "/api/config", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}

		var prefs config.Preferences
		if err := json.NewDecoder(w.Body).Decode(&prefs); err != nil {
			t.Fatal(err)
		}
		if !prefs.FooterTokens {
			t.Error("expected default FooterTokens to be true")
		}
	})

	t.Run("set config invalid key", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"key":   "invalid.key",
			"value": "value",
		})
		req := newAuthedRequest(srv, "POST", "/api/config", bytes.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})
}

func TestHandleGetConfig_masksSecrets(t *testing.T) {
	srv, _ := newTestServer(t)
	secrets := map[string]*string{
		"anthropic_api_key": &srv.prefs.AnthropicAPIKey,
		"openai_api_key":    &srv.prefs.OpenAIAPIKey,
		"brave_api_key":     &srv.prefs.BraveAPIKey,
		"textbelt_api_key":  &srv.prefs.TextbeltAPIKey,
		"daemon_auth_token": &srv.prefs.DaemonAuthToken,
		"slack_bot_token":   &srv.prefs.SlackBotToken,
		"slack_app_token":   &srv.prefs.SlackAppToken,
	}
	for field, value := range secrets {
		*value = "plain-" + field + "-secret-wxyz"
	}
	srv.prefs.Model = "claude-sonnet"
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, newAuthedRequest(srv, "GET", "/api/config", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	for field := range secrets {
		t.Run(field+" is masked", func(t *testing.T) {
			if strings.Contains(body, "plain-"+field) {
				t.Fatalf("GET /api/config exposed %s", field)
			}
			if got[field] != "****wxyz" {
				t.Errorf("%s = %v, want ****wxyz so the Hub can still show it as saved", field, got[field])
			}
		})
	}
	if got["model"] != "claude-sonnet" {
		t.Errorf("model = %v, want claude-sonnet", got["model"])
	}
	if got["footer_tokens"] != true {
		t.Errorf("footer_tokens = %v, want true", got["footer_tokens"])
	}
}

func TestHandleSetConfig_validKey(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	body, _ := json.Marshal(map[string]string{
		"key":   "footer.tokens",
		"value": "false",
	})
	req := newAuthedRequest(srv, "POST", "/api/config", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["status"] != "ok" {
		t.Errorf("expected status ok, got %q", resp["status"])
	}
}

func TestHandleSetConfig_invalidBody(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	req := newAuthedRequest(srv, "POST", "/api/config", strings.NewReader("not json"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleMCPTools_noManager(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	req := newAuthedRequest(srv, "GET", "/api/mcp/tools", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var resp map[string]any
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	tools, ok := resp["tools"].([]any)
	if !ok {
		t.Fatal("expected tools array")
	}
	if len(tools) != 0 {
		t.Errorf("expected empty tools, got %d", len(tools))
	}
}

func TestHandleSetConfig_modelKeysWithoutProvider(t *testing.T) {
	tests := []struct {
		name string
		key  string
	}{
		{"compact model", "model.compact"},
		{"title model", "model.title"},
		{"tags model", "model.tags"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newTestServer(t) // no native provider, like a hosted-only worker
			mux := http.NewServeMux()
			srv.registerRoutes(mux)

			body, _ := json.Marshal(map[string]string{"key": tc.key, "value": "claude-haiku"})
			req := newAuthedRequest(srv, "POST", "/api/config", bytes.NewReader(body))
			w := httptest.NewRecorder()
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("handler panicked: %v", r)
					}
				}()
				mux.ServeHTTP(w, req)
			}()
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			if !srv.mu.TryLock() {
				t.Fatal("server mutex left locked after request")
			}
			srv.mu.Unlock()
		})
	}
}
