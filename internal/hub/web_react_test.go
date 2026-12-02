// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/store"
)

func TestReactDashboard(t *testing.T) {
	h := newTestHub(t)
	h.SetStore(store.NewStoreWithDB(h.db))
	mux := http.NewServeMux()
	h.registerRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("unauthenticated dashboard returned %d", w.Code)
	}

	req.AddCookie(&http.Cookie{Name: "hub_token", Value: h.token})
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var page reactDashboard
	err := json.Unmarshal(w.Body.Bytes(), &page)
	if w.Code != http.StatusOK || err != nil || page.Page != "dashboard" {
		t.Fatalf("expected dashboard JSON, status %d, decode error %v", w.Code, err)
	}
	if strings.Contains(w.Body.String(), h.token) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("dashboard JSON must omit the credential and disable caching")
	}

	req.Header.Del("Accept")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	_, bundleErr := fs.Stat(staticFS, "static/react/app.js")
	if got := strings.Contains(w.Body.String(), `id="hub-react"`); got != (bundleErr == nil) {
		t.Fatal("dashboard should select React only when the bundle is embedded")
	}

	req.Header.Set("HX-Request", "true")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "<!DOCTYPE html>") {
		t.Fatalf("expected a dashboard fragment, status %d", w.Code)
	}
}
