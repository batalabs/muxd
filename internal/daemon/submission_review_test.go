// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOverlappingSubmissionsDoNotClaimDifferentKeys(t *testing.T) {
	srv, st := newTestServer(t)
	session, err := st.CreateSession(t.TempDir(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]string{"text": "fixture"}
	w := httptest.NewRecorder()
	first := srv.reserveSubmit(w, session.ID, "first", payload)
	if first == nil {
		t.Fatal("could not reserve the first submission")
	}
	defer first.cancel()

	for _, key := range []string{"", "first", "different"} {
		w = httptest.NewRecorder()
		if next := srv.reserveSubmit(w, session.ID, key, payload); next != nil || w.Code != http.StatusConflict {
			t.Fatalf("overlapping submission %q was accepted", key)
		}
	}
	if _, err := st.GetSubmission(session.ID, "different"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("a rejected key must remain available for a later attempt")
	}
}

func TestPrivateAppStorageCannotBeDownloaded(t *testing.T) {
	isolateQRProfile(t)
	srv, _ := newTestServer(t)
	path, err := LockfilePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture-only"), 0o600); err != nil {
		t.Fatal(err)
	}
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	credential := filepath.Join(codexHome, "auth.json")
	if err := os.WriteFile(credential, []byte("fixture-only"), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	for _, path := range []string{path, credential} {
		w := httptest.NewRecorder()
		req := newAuthedRequest(srv, http.MethodGet, "/api/fs/download?path="+url.QueryEscape(path), nil)
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "fixture-only") {
			t.Fatalf("private download was not rejected: %d", w.Code)
		}
	}
}
