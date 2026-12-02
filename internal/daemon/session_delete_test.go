// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/store"
)

func TestDeleteSession_dropsBroadcaster(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, err := st.CreateSession(t.TempDir(), "test-model")
	if err != nil {
		t.Fatal(err)
	}
	srv.broadcasters.GetOrCreate(sess.ID)

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, newAuthedRequest(srv, "DELETE", "/api/sessions/"+sess.ID, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	srv.broadcasters.mu.RLock()
	_, kept := srv.broadcasters.broadcasters[sess.ID]
	srv.broadcasters.mu.RUnlock()
	if kept {
		t.Fatal("deleted session's event broadcaster was kept")
	}
}

func TestDeleteSession_hidesStoreErrors(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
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
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, err := st.CreateSession(t.TempDir(), "test-model")
	if err != nil {
		t.Fatal(err)
	}
	// Break the delete transaction so the store returns a raw SQLite error.
	if _, err := db.Exec("DROP TABLE workers"); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, newAuthedRequest(srv, "DELETE", "/api/sessions/"+sess.ID, nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", w.Code, w.Body.String())
	}
	if body := w.Body.String(); strings.Contains(body, "workers") || strings.Contains(strings.ToLower(body), "sql") {
		t.Fatalf("response leaks store error detail: %s", body)
	}
}
