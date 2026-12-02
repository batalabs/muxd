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
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"

	_ "modernc.org/sqlite"
)

func TestCreateSession(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	body, _ := json.Marshal(map[string]string{
		"project_path": "/tmp/test",
		"model_id":     "test-model",
	})
	req := newAuthedRequest(srv, "POST", "/api/sessions", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["session_id"] == "" {
		t.Error("expected non-empty session_id")
	}
}

func TestListSessions(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	// Create two sessions
	_, _ = st.CreateSession("/tmp/test", "model-a")
	_, _ = st.CreateSession("/tmp/test", "model-b")

	req := newAuthedRequest(srv, "GET", "/api/sessions?project=/tmp/test&limit=10", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var sessions []domain.Session
	if err := json.NewDecoder(w.Body).Decode(&sessions); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Errorf("expected 2 sessions, got %d", len(sessions))
	}
}

func TestGetSession(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	req := newAuthedRequest(srv, "GET", "/api/sessions/"+sess.ID, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestGetSessionNotFound(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	req := newAuthedRequest(srv, "GET", "/api/sessions/nonexistent", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestGetMessages(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")
	_ = st.AppendMessage(sess.ID, "user", "hello", 0)
	_ = st.AppendMessage(sess.ID, "assistant", "hi there", 10)

	req := newAuthedRequest(srv, "GET", "/api/sessions/"+sess.ID+"/messages", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var msgs []domain.TranscriptMessage
	if err := json.NewDecoder(w.Body).Decode(&msgs); err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Errorf("expected 2 messages, got %d", len(msgs))
	}
}

func TestGetMessages_CarriesStoredTimes(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	sess, _ := st.CreateSession("/tmp/test", "model-a")

	t.Run("an empty session answers null", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, newAuthedRequest(srv, "GET", "/api/sessions/"+sess.ID+"/messages", nil))
		if got := strings.TrimSpace(w.Body.String()); got != "null" {
			t.Fatalf("body = %q, want null", got)
		}
	})
	t.Run("each message carries created_at", func(t *testing.T) {
		if err := st.AppendMessage(sess.ID, "user", "hello", 0); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, newAuthedRequest(srv, "GET", "/api/sessions/"+sess.ID+"/messages", nil))
		var msgs []struct {
			Role      string
			Content   string
			CreatedAt time.Time `json:"created_at"`
		}
		if err := json.NewDecoder(w.Body).Decode(&msgs); err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 || msgs[0].Role != "user" || msgs[0].Content != "hello" || msgs[0].CreatedAt.IsZero() {
			t.Fatalf("messages = %+v, want one user message with a time", msgs)
		}
	})
}

func TestSetModel(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	body, _ := json.Marshal(map[string]string{
		"label":    "gpt-4o",
		"model_id": "gpt-4o",
	})
	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/model", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSetModelSwitchesProviderFromOllamaToAnthropic(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	// Start as ollama provider.
	ollamaProv, err := provider.GetProvider("ollama")
	if err != nil {
		t.Fatalf("getting ollama provider: %v", err)
	}
	srv.provider = ollamaProv
	srv.modelID = "gemma3:4b"
	srv.modelLabel = "gemma3:4b"
	srv.prefs.AnthropicAPIKey = "test-anthropic-key"

	sess, _ := st.CreateSession("/tmp/test", "gemma3:4b")

	body, _ := json.Marshal(map[string]string{
		"label":    "claude-sonnet-4-6",
		"model_id": "claude-sonnet-4-6",
	})
	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/model", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if srv.provider == nil || srv.provider.Name() != "anthropic" {
		t.Fatalf("expected provider anthropic, got %#v", srv.provider)
	}
	if srv.apiKey != "test-anthropic-key" {
		t.Fatal("server did not load the fixture Anthropic API key")
	}
}

func TestHandleBranch(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")
	// Add a message so branching has something
	_ = st.AppendMessage(sess.ID, "user", "hello", 0)
	_ = st.AppendMessage(sess.ID, "assistant", "hi", 10)

	body, _ := json.Marshal(map[string]int{"at_sequence": 1})
	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/branch", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var newSess domain.Session
	if err := json.NewDecoder(w.Body).Decode(&newSess); err != nil {
		t.Fatal(err)
	}
	if newSess.ID == "" || newSess.ID == sess.ID {
		t.Error("expected a new session ID from branch")
	}
}

func TestHandleBranch_invalidBody(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/branch", strings.NewReader("bad json"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleCreateSession_invalidBody(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	req := newAuthedRequest(srv, "POST", "/api/sessions", strings.NewReader("bad json"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleSetModel_invalidBody(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/model", strings.NewReader("bad"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleListSessions_withLimit(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	for i := 0; i < 5; i++ {
		_, _ = st.CreateSession("/tmp/test", "model-a")
	}

	req := newAuthedRequest(srv, "GET", "/api/sessions?project=/tmp/test&limit=2", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var sessions []domain.Session
	if err := json.NewDecoder(w.Body).Decode(&sessions); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Errorf("expected 2 sessions with limit=2, got %d", len(sessions))
	}
}
