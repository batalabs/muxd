// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestWebUIServing(t *testing.T) {
	t.Run("non-API routes redirect to login", func(t *testing.T) {
		h := newTestHub(t)
		mux := http.NewServeMux()
		h.registerRoutes(mux)

		req := httptest.NewRequest("GET", "/workers", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		// Without auth cookie, should redirect to /login
		if w.Code != 303 {
			t.Errorf("expected 303 redirect to login, got %d", w.Code)
		}
		loc := w.Header().Get("Location")
		if loc != "/login" {
			t.Errorf("expected redirect to /login, got %q", loc)
		}
	})

	t.Run("login page renders", func(t *testing.T) {
		h := newTestHub(t)
		mux := http.NewServeMux()
		h.registerRoutes(mux)

		req := httptest.NewRequest("GET", "/login", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != 200 {
			t.Errorf("expected 200, got %d", w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(strings.ToLower(body), "muxd hub") {
			t.Errorf("expected login page with 'muxd hub', got %q", body[:min(200, len(body))])
		}
		if strings.Contains(body, h.token) || strings.Contains(body, "data-token=") {
			t.Error("unauthenticated login page exposes hub credentials")
		}
	})

	t.Run("login form does not accept the local credential", func(t *testing.T) {
		h := newTestHub(t)
		mux := http.NewServeMux()
		h.registerRoutes(mux)

		form := strings.NewReader("token=" + h.token)
		req := httptest.NewRequest("POST", "/login", form)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/login" {
			t.Errorf("POST /login = %d to %q, want 303 to /login", w.Code, loc)
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == "hub_token" {
				t.Error("POST /login signed the browser in with a typed credential")
			}
		}
	})

	t.Run("static assets are served from embedded FS", func(t *testing.T) {
		h := newTestHub(t)
		mux := http.NewServeMux()
		h.registerRoutes(mux)

		get := func(path string) string {
			t.Helper()
			req := httptest.NewRequest("GET", path, nil)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s: expected 200, got %d", path, w.Code)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
				t.Errorf("GET %s: expected text/css, got %q", path, ct)
			}
			return w.Body.String()
		}

		// style.css is the entry point; it pulls in the parts with @import.
		entry := get("/static/style.css")
		imports := regexp.MustCompile(`@import url\('([^']+)'\);`).FindAllStringSubmatch(entry, -1)
		if len(imports) == 0 {
			t.Fatalf("expected @import lines in style.css, got %q", entry)
		}
		var all strings.Builder
		for _, m := range imports {
			all.WriteString(get(m[1]))
		}
		if !strings.Contains(all.String(), "--bg") {
			t.Error("expected imported CSS to define the --bg token")
		}
	})
}
