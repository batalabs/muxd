// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The hub_token cookie is SameSite=Strict, but a page on another localhost
// port is same-site, so the browser still attaches the cookie to its POSTs.
func TestHub_WithWebAuth_originCheck(t *testing.T) {
	tests := []struct {
		name     string
		origin   string
		wantCode int
		wantSave bool
	}{
		{name: "rejects a write from another port on the same host", origin: "http://127.0.0.1:3000", wantCode: http.StatusForbidden},
		{name: "rejects a write from another site", origin: "https://attacker.example", wantCode: http.StatusForbidden},
		{name: "rejects an opaque origin", origin: "null", wantCode: http.StatusForbidden},
		{name: "allows a same-origin write", origin: "http://127.0.0.1:4000", wantCode: http.StatusOK, wantSave: true},
		{name: "allows a write without an Origin header", wantCode: http.StatusOK, wantSave: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			mux := newTestMux(h)

			form := url.Values{"key": {"stack"}, "value": {"Go"}}
			req := httptest.NewRequest("POST", "http://127.0.0.1:4000/memory", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(&http.Cookie{Name: "hub_token", Value: h.token})
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)

			if w.Code != tc.wantCode {
				t.Errorf("expected %d, got %d", tc.wantCode, w.Code)
			}
			var count int
			if err := h.db.QueryRow(`SELECT count(*) FROM memory WHERE key = 'stack'`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if saved := count == 1; saved != tc.wantSave {
				t.Errorf("memory saved = %v, want %v", saved, tc.wantSave)
			}
		})
	}
}
