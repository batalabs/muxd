// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithAuth_limitsRequestBody(t *testing.T) {
	padding := strings.Repeat(" ", 2<<20) // larger than the default limit
	uploadDir := t.TempDir()
	upload, err := json.Marshal(map[string]string{
		"dir":  uploadDir,
		"name": "big.bin",
		"data": base64.StdEncoding.EncodeToString(make([]byte, 2<<20)),
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		target   string
		body     string
		accepted bool
	}{
		{"rejects oversized body on small endpoint", "/api/sessions", `{"project_path":"/tmp/p"` + padding + `}`, false},
		{"accepts small body", "/api/sessions", `{"project_path":"/tmp/p"}`, true},
		{"accepts large upload", "/api/fs/upload", string(upload), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newTestServer(t)
			if tc.target == "/api/fs/upload" {
				srv.SetPairedWorkspace(uploadDir) // uploads are confined to the project folder
			}
			mux := http.NewServeMux()
			srv.registerRoutes(mux)

			req := newAuthedRequest(srv, http.MethodPost, tc.target, strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)

			if got := w.Code == http.StatusOK; got != tc.accepted {
				t.Fatalf("accepted = %v (status %d), want %v: %s", got, w.Code, tc.accepted, w.Body.String())
			}
		})
	}
}
