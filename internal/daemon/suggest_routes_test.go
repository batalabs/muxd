// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleSuggest(t *testing.T) {
	srv, st := newTestServer(t)
	srv.SetAgentFactory(stubAgentFactory())
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	sess, err := st.CreateSession("/tmp/test", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		id     string
		auth   bool
		status int
	}{
		{"a session with no exchange answers with no suggestion", sess.ID, true, http.StatusOK},
		{"unknown session", "missing", true, http.StatusNotFound},
		{"requires the worker token", sess.ID, false, http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := "/api/sessions/" + tc.id + "/suggest"
			req := httptest.NewRequest(http.MethodPost, target, nil)
			if tc.auth {
				req = newAuthedRequest(srv, http.MethodPost, target, nil)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.status != http.StatusOK {
				return
			}
			var body map[string]string
			if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if s, ok := body["suggestion"]; !ok || s != "" {
				t.Errorf("body = %v, want an empty suggestion", body)
			}
		})
	}
}

func TestDaemonClient_SuggestFollowUp(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		wantErr bool
	}{
		{"returns the suggestion", http.StatusOK, `{"suggestion":"Run the tests"}`, "Run the tests", false},
		{"empty suggestion", http.StatusOK, `{"suggestion":""}`, "", false},
		{"worker error", http.StatusNotFound, `{"error":"no"}`, "", true},
		{"bad body", http.StatusOK, `not json`, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/api/sessions/s1/suggest") {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer tok" {
					t.Errorf("missing token")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer ts.Close()
			c := &DaemonClient{baseURL: ts.URL, httpClient: http.DefaultClient}
			c.SetAuthToken("tok")
			got, err := c.SuggestFollowUp("s1")
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Errorf("got %q, err %v", got, err)
			}
		})
	}
}
