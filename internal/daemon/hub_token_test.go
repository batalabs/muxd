// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func requestWithToken(mux *http.ServeMux, method, target, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestServer_HubTokenOnBuiltInHubIsTheWorkerToken(t *testing.T) {
	srv, _ := newTestServer(t)
	if srv.HubAuthToken() != srv.AuthToken() {
		t.Fatal("without a separate Hub token the Hub must use the worker token")
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	if w := requestWithToken(mux, http.MethodGet, "/api/config", srv.HubAuthToken(), nil); w.Code != http.StatusOK {
		t.Fatalf("built-in Hub GET /api/config: HTTP %d", w.Code)
	}
}

func TestServer_SharedHubTokenCannotUseWorkerSettings(t *testing.T) {
	srv, _ := newTestServer(t)
	hubToken := srv.EnableHubToken()
	if hubToken == "" || hubToken == srv.AuthToken() || srv.HubAuthToken() != hubToken {
		t.Fatalf("EnableHubToken returned %q; worker token %q", hubToken, srv.AuthToken())
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	setBody, _ := json.Marshal(map[string]string{"key": "footer.cost", "value": "false"})

	tests := []struct {
		name   string
		method string
		target string
		token  string
		body   []byte
		want   int
	}{
		{"Hub cannot read config", http.MethodGet, "/api/config", hubToken, nil, http.StatusForbidden},
		{"Hub cannot change config", http.MethodPost, "/api/config", hubToken, setBody, http.StatusForbidden},
		{"Hub cannot read the pairing QR code", http.MethodGet, "/api/qrcode", hubToken, nil, http.StatusForbidden},
		{"Hub cannot rotate the worker token", http.MethodPost, "/api/qrcode/regenerate", hubToken, nil, http.StatusForbidden},
		{"Hub can still list sessions", http.MethodGet, "/api/sessions", hubToken, nil, http.StatusOK},
		{"the worker token can read config", http.MethodGet, "/api/config", srv.AuthToken(), nil, http.StatusOK},
		{"a wrong token is unauthorized", http.MethodGet, "/api/config", "wrong", nil, http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if w := requestWithToken(mux, tc.method, tc.target, tc.token, tc.body); w.Code != tc.want {
				t.Fatalf("HTTP %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
	if !srv.prefs.FooterCost {
		t.Error("the Hub's refused POST changed the setting")
	}
}
