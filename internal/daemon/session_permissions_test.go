// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/permissions"
)

func postSessionPermissions(srv *Server, mux *http.ServeMux, sessionID, mode string, authed bool) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"mode": mode})
	target := "/api/sessions/" + sessionID + "/permissions"
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	if authed {
		req = newAuthedRequest(srv, http.MethodPost, target, bytes.NewReader(body))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestHandleSessionPermissions(t *testing.T) {
	srv, st := newTestServer(t)
	srv.SetAgentFactory(stubAgentFactory())
	srv.prefs.PermissionsMode = permissions.ModeAsk
	if err := config.SavePreferences(*srv.prefs); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	first, err := st.CreateSession("/tmp/project", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateSession("/tmp/project", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	savedBefore, err := os.ReadFile(config.ConfigFilePath())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("requires authentication", func(t *testing.T) {
		if w := postSessionPermissions(srv, mux, first.ID, permissions.ModeAcceptEdits, false); w.Code != http.StatusUnauthorized {
			t.Fatalf("HTTP %d, want 401", w.Code)
		}
		srv.mu.Lock()
		ag := srv.agents[first.ID]
		srv.mu.Unlock()
		if ag != nil && ag.SessionPermissionMode() != "" {
			t.Fatal("unauthenticated request changed the session")
		}
	})
	t.Run("rejects modes other than accept-edits and full-auto", func(t *testing.T) {
		if w := postSessionPermissions(srv, mux, first.ID, permissions.ModeAsk, true); w.Code != http.StatusBadRequest {
			t.Fatalf("HTTP %d, want 400: %s", w.Code, w.Body.String())
		}
	})
	t.Run("unknown session is not found", func(t *testing.T) {
		if w := postSessionPermissions(srv, mux, "no-such-session", permissions.ModeAcceptEdits, true); w.Code != http.StatusNotFound {
			t.Fatalf("HTTP %d, want 404: %s", w.Code, w.Body.String())
		}
	})
	t.Run("applies to that session only", func(t *testing.T) {
		w := postSessionPermissions(srv, mux, first.ID, permissions.ModeAcceptEdits, true)
		if w.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		ag1, err := srv.getOrCreateAgent(first.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := ag1.SessionPermissionMode(); got != permissions.ModeAcceptEdits {
			t.Errorf("first session override = %q", got)
		}
		ag2, err := srv.getOrCreateAgent(second.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := ag2.SessionPermissionMode(); got != "" {
			t.Errorf("second session override = %q, want none", got)
		}
	})
	t.Run("leaves the saved mode unchanged", func(t *testing.T) {
		if got := srv.prefs.PermissionsMode; got != permissions.ModeAsk {
			t.Errorf("worker saved mode = %q", got)
		}
		after, err := os.ReadFile(config.ConfigFilePath())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(savedBefore, after) {
			t.Errorf("config.json changed:\n%s", after)
		}
		if strings.Contains(string(after), permissions.ModeAcceptEdits) {
			t.Errorf("config.json saved accept-edits")
		}
	})
	t.Run("a new session starts from the saved mode", func(t *testing.T) {
		third, err := st.CreateSession("/tmp/project", "test-model")
		if err != nil {
			t.Fatal(err)
		}
		ag, err := srv.getOrCreateAgent(third.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := ag.SessionPermissionMode(); got != "" {
			t.Errorf("new session override = %q, want none", got)
		}
	})
	t.Run("an empty mode clears the override", func(t *testing.T) {
		if w := postSessionPermissions(srv, mux, first.ID, "", true); w.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		ag, _ := srv.getOrCreateAgent(first.ID)
		if got := ag.SessionPermissionMode(); got != "" {
			t.Errorf("override after clear = %q", got)
		}
	})
}

func TestDaemonClient_SetSessionPermissionMode(t *testing.T) {
	srv, st := newTestServer(t)
	srv.SetAgentFactory(stubAgentFactory())
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	sess, err := st.CreateSession("/tmp/project", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)
	client.SetAuthToken(srv.AuthToken())

	if err := client.SetSessionPermissionMode(sess.ID, permissions.ModeAcceptEdits); err != nil {
		t.Fatalf("SetSessionPermissionMode: %v", err)
	}
	ag, _ := srv.getOrCreateAgent(sess.ID)
	if got := ag.SessionPermissionMode(); got != permissions.ModeAcceptEdits {
		t.Errorf("override = %q", got)
	}
	if err := client.SetSessionPermissionMode("missing", permissions.ModeAcceptEdits); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing session error = %v, want an HTTP 404 error", err)
	}
}
