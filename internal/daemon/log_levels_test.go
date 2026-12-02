// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

// Routine session lines go to the local log at debug level, so the Hub's
// Logs page (fed by the forwarder, which only sees Printf lines) skips them.
func TestSessionCreatedLogsAtDebug(t *testing.T) {
	if err := os.MkdirAll(filepath.Dir(config.LogPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	logger := config.NewLogger()
	t.Cleanup(logger.Close)
	forwarded := make(chan string, 16)
	logger.SetForwarder(func(_, message string) { forwarded <- message })

	srv, _ := newTestServer(t)
	srv.SetLogger(logger)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	body, _ := json.Marshal(map[string]string{"project_path": t.TempDir(), "model_id": "test-model"})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, newAuthedRequest(srv, http.MethodPost, "/api/sessions", bytes.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("create session = %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(config.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if want := "[debug] session created id=" + resp["session_id"]; !strings.Contains(string(data), want) {
		t.Errorf("local log lacks %q:\n%s", want, data)
	}
	select {
	case msg := <-forwarded:
		if strings.Contains(msg, "session created") {
			t.Errorf("forwarded routine line to the Hub: %q", msg)
		}
	default:
	}
}

func TestServerLogLevels(t *testing.T) {
	tests := []struct {
		name string
		log  func(s *Server)
		want string
	}{
		{"logf forwards info", func(s *Server) { s.logf("server starting") }, "info server starting"},
		{"warnf forwards warn", func(s *Server) { s.warnf("mcp: %s is waiting for approval", "repo") }, "warn mcp: repo is waiting for approval"},
		{"errorf forwards error", func(s *Server) { s.errorf("scheduler tool=%s failed", "bash") }, "error scheduler tool=bash failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			forwarded := make(chan string, 1)
			logger := &config.Logger{} // no file
			logger.SetForwarder(func(level, message string) { forwarded <- level + " " + message })
			srv, _ := newTestServer(t)
			srv.SetLogger(logger)
			tc.log(srv)
			select {
			case got := <-forwarded:
				if got != tc.want {
					t.Errorf("forwarded %q, want %q", got, tc.want)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("nothing forwarded, want %q", tc.want)
			}
		})
	}
}
