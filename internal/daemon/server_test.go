// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"

	_ "modernc.org/sqlite"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:?_pragma=journal_mode(wal)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	st, err := store.NewFromDB(db)
	if err != nil {
		t.Fatal(err)
	}

	prefs := config.DefaultPreferences()
	srv := NewServer(st, "test-key", "test-model", "test-label", nil, &prefs)
	return srv, st
}

func newAuthedRequest(srv *Server, method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Authorization", "Bearer "+srv.AuthToken())
	return req
}

func TestHealthEndpoint(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	req := httptest.NewRequest("GET", "/api/health", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var resp map[string]any
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["status"] != "ok" {
		t.Errorf("expected status ok, got %v", resp["status"])
	}
}

func TestWriteSSE(t *testing.T) {
	w := httptest.NewRecorder()
	// httptest.ResponseRecorder implements http.Flusher
	var flusher http.Flusher = w

	writeSSE(w, flusher, "delta", map[string]string{"text": "hello"})

	body := w.Body.String()
	if !strings.Contains(body, "event: delta") {
		t.Error("expected SSE event header")
	}
	if !strings.Contains(body, `"text":"hello"`) {
		t.Error("expected SSE data")
	}
}

func TestAuthMiddleware(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	t.Run("rejects missing auth", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/sessions", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("rejects wrong token", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/sessions", nil)
		req.Header.Set("Authorization", "Bearer wrong-token")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", w.Code)
		}
	})

	t.Run("accepts valid Bearer token", func(t *testing.T) {
		req := newAuthedRequest(srv, "GET", "/api/sessions", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
	})

	t.Run("accepts raw token without Bearer prefix", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/sessions", nil)
		req.Header.Set("Authorization", srv.AuthToken())
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
	})
}

func TestGenerateAuthToken(t *testing.T) {
	token := generateAuthToken()
	if len(token) != 64 { // 32 bytes * 2 hex chars
		t.Errorf("expected 64-char hex token, got length %d", len(token))
	}

	// Should be different each time
	token2 := generateAuthToken()
	if token == token2 {
		t.Error("expected unique tokens")
	}
}

func TestNewServer(t *testing.T) {
	prefs := config.DefaultPreferences()
	srv := NewServer(nil, "key", "model", "label", nil, &prefs)
	if srv == nil {
		t.Fatal("expected non-nil server")
	}
	if srv.AuthToken() == "" {
		t.Error("expected non-empty auth token")
	}
	if srv.agents == nil {
		t.Error("expected initialized agents map")
	}
	if srv.askChans == nil {
		t.Error("expected initialized askChans map")
	}
}

func TestSetAgentFactory(t *testing.T) {
	srv, _ := newTestServer(t)
	if srv.newAgent != nil {
		t.Error("expected nil newAgent initially")
	}
	srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, st *store.Store, sess *domain.Session, prov provider.Provider) *agent.Service {
		return nil
	})
	if srv.newAgent == nil {
		t.Error("expected newAgent to be set")
	}
}

func TestSetDetectGitRepo(t *testing.T) {
	srv, _ := newTestServer(t)
	if srv.detectGitRepo != nil {
		t.Error("expected nil detectGitRepo initially")
	}
	srv.SetDetectGitRepo(func(string) (string, bool) { return "/repo", true })
	if srv.detectGitRepo == nil {
		t.Error("expected detectGitRepo to be set")
	}
}

func TestSetQuiet(t *testing.T) {
	srv, _ := newTestServer(t)
	if srv.quiet {
		t.Error("expected quiet=false initially")
	}
	srv.SetQuiet(true)
	if !srv.quiet {
		t.Error("expected quiet=true after SetQuiet")
	}
}

func TestWriteJSON(t *testing.T) {
	w := httptest.NewRecorder()
	writeJSON(w, http.StatusCreated, map[string]string{"key": "value"})

	if w.Code != http.StatusCreated {
		t.Errorf("expected 201, got %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected application/json, got %q", ct)
	}
	if !strings.Contains(w.Body.String(), `"key":"value"`) {
		t.Errorf("expected JSON body, got %q", w.Body.String())
	}
}
