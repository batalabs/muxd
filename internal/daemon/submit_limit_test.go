// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// submitBodyOfSize returns a valid submit request of exactly n bytes.
func submitBodyOfSize(t *testing.T, n int) []byte {
	t.Helper()
	empty, _ := json.Marshal(map[string]string{"text": ""})
	body, _ := json.Marshal(map[string]string{"text": strings.Repeat("a", n-len(empty))})
	if len(body) != n {
		t.Fatalf("built %d bytes, want %d", len(body), n)
	}
	return body
}

func TestHandleSubmit_bodyLimit(t *testing.T) {
	if maxSubmitBody != 20<<20 {
		t.Fatalf("maxSubmitBody = %d, want exactly 20 MiB to match the Hub", maxSubmitBody)
	}
	tests := []struct {
		name string
		size int
		want int
	}{
		// The session does not exist, so a body within the limit gets 404.
		{"exactly 20 MiB is accepted", maxSubmitBody, http.StatusNotFound},
		{"one byte over is refused", maxSubmitBody + 1, http.StatusRequestEntityTooLarge},
	}
	srv, _ := newTestServer(t)
	srv.SetAgentFactory(stubAgentFactory())
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, newAuthedRequest(srv, http.MethodPost, "/api/sessions/missing/submit", bytes.NewReader(submitBodyOfSize(t, tc.size))))
			if w.Code != tc.want {
				t.Fatalf("HTTP %d, want %d: %.200s", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusRequestEntityTooLarge && !strings.Contains(w.Body.String(), "20 MiB") {
				t.Errorf("413 body does not explain the limit: %s", w.Body.String())
			}
		})
	}
}

func TestDaemonClient_SubmitTooLarge(t *testing.T) {
	srv, st := newTestServer(t)
	srv.SetAgentFactory(stubAgentFactory())
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	sess, err := st.CreateSession("/tmp/project", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)
	client.SetAuthToken(srv.AuthToken())

	err = client.Submit(sess.ID, strings.Repeat("x", maxSubmitBody), nil, "", func(SSEEvent) {})
	if err == nil {
		t.Fatal("Submit of an oversized message succeeded")
	}
	msg := err.Error()
	if !strings.Contains(msg, "too large") || !strings.Contains(msg, "20 MiB") || strings.Contains(msg, "{") {
		t.Errorf("error = %q, want a plain message naming the 20 MiB limit", msg)
	}
}
