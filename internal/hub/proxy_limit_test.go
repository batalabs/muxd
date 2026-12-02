// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestHubProxyCapsRequestBodies(t *testing.T) {
	var received atomic.Int64
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		received.Store(n)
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

	tests := []struct {
		name       string
		size       int
		streamed   bool
		wantStatus int
	}{
		{name: "forwards a body at the cap", size: maxProxiedSubmitBody, wantStatus: http.StatusOK},
		{name: "refuses a declared body over the cap", size: maxProxiedSubmitBody + 1, wantStatus: http.StatusRequestEntityTooLarge},
		{name: "refuses a streamed body over the cap", size: maxProxiedSubmitBody + 1, streamed: true, wantStatus: http.StatusRequestEntityTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			received.Store(-1)
			body := bytes.Repeat([]byte("a"), tc.size)
			req := httptest.NewRequest(http.MethodPost, "/api/hub/proxy/"+n.ID+"/api/sessions/s1/submit", bytes.NewReader(body))
			if tc.streamed {
				req.ContentLength = -1
				req.Body = io.NopCloser(bytes.NewReader(body))
			}
			req.Header.Set("Authorization", "Bearer "+h.token)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK && received.Load() != int64(tc.size) {
				t.Fatalf("node received %d bytes, want %d", received.Load(), tc.size)
			}
			if tc.wantStatus != http.StatusOK && received.Load() != -1 {
				t.Fatal("an oversized body reached the node")
			}
		})
	}
}
