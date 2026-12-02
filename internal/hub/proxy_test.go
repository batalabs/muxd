// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestHubProxyBlocksDaemonTokenRotation(t *testing.T) {
	h := newTestHub(t)
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/hub/proxy/node/api/qrcode/regenerate", nil)
	req.Header.Set("Authorization", "Bearer "+h.token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("want HTTP 409 before proxying token rotation, got %d", w.Code)
	}
}

func TestHubProxyRejectsAndDropsTokenQuery(t *testing.T) {
	var forwarded string
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
	}))
	defer node.Close()
	u, err := url.Parse(node.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	h := newTestHub(t)
	n, err := h.registerNode("proxy-node", u.Hostname(), port, "node-token", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	path := "/api/hub/proxy/" + n.ID + "/api/sessions?token=" + h.token + "&limit=5"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("a ?token= query credential got HTTP %d, want 401", w.Code)
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+h.token)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("want HTTP 200 from proxied node, got %d", w.Code)
	}
	if strings.Contains(forwarded, "token") || forwarded != "limit=5" {
		t.Fatalf("node received query %q; a query credential must not be forwarded", forwarded)
	}
}

func TestSameToken(t *testing.T) {
	tests := []struct {
		name      string
		got, want string
		match     bool
	}{
		{"equal tokens match", "abc", "abc", true},
		{"different tokens do not match", "abd", "abc", false},
		{"empty credential never matches", "", "", false},
		{"prefix does not match", "ab", "abc", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sameToken(tt.got, tt.want); got != tt.match {
				t.Fatalf("sameToken(%q, %q) = %v", tt.got, tt.want, got)
			}
		})
	}
}
