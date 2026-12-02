// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleSystem(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.machine.SysRoot = t.TempDir()
	srv.machine.GPU = func(context.Context) ([]byte, error) { return nil, errors.New("no GPU in tests") }
	hubToken := srv.EnableHubToken()
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	tests := []struct {
		name   string
		token  string
		status int
	}{
		{name: "refuses a request without a token", token: "", status: http.StatusUnauthorized},
		{name: "refuses a wrong token", token: "not-the-token", status: http.StatusUnauthorized},
		{name: "answers the worker token", token: srv.AuthToken(), status: http.StatusOK},
		{name: "answers a shared Hub's token", token: hubToken, status: http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/system", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			if tc.status != http.StatusOK {
				return
			}
			var report map[string]json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
				t.Fatalf("decoding: %v: %s", err, w.Body)
			}
			for _, key := range []string{"collected_at", "machine", "cpu", "memory", "swap", "disks", "processes", "uptime_seconds", "running_sessions"} {
				if _, ok := report[key]; !ok {
					t.Errorf("report has no %q: %s", key, w.Body)
				}
			}
			if string(report["running_sessions"]) != "[]" {
				t.Errorf("running_sessions = %s, want []", report["running_sessions"])
			}
			var procs struct {
				Total int                          `json:"total"`
				Top   []map[string]json.RawMessage `json:"top"`
			}
			if err := json.Unmarshal(report["processes"], &procs); err != nil {
				t.Fatal(err)
			}
			if procs.Total == 0 {
				t.Error("no processes counted")
			}
			for _, p := range procs.Top {
				for key := range p {
					if key != "pid" && key != "name" && key != "cpu" && key != "memory_bytes" {
						t.Errorf("process entry has %q; only pid, name, cpu and memory are reported", key)
					}
				}
			}
			body := strings.ToLower(w.Body.String())
			for _, leak := range []string{"cmdline", "command_line", "args", "environ"} {
				if strings.Contains(body, `"`+leak+`"`) {
					t.Errorf("report contains %q", leak)
				}
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Error("report may be cached")
			}
		})
	}
}
