// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

const systemFixture = `{"machine":{"hostname":"box","os":"Ubuntu 24.04.1 LTS"},"cpu":{"total":12.5,"cores":[10,15]},"running_sessions":["s1"]}`

// newSystemWorker serves GET /api/system with status and body, counting the
// requests that carry the right bearer token.
func newSystemWorker(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/system" || r.Header.Get("Authorization") != "Bearer worker-token" {
			http.Error(w, "unexpected request", http.StatusTeapot)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func systemRequest(nodeID string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/hub/nodes/"+nodeID+"/system", nil)
	req.SetPathValue("id", nodeID)
	return req
}

func TestHandleNodeSystem(t *testing.T) {
	tests := []struct {
		name         string
		status       string // the node's status; "" means it is not on the Hub
		workerStatus int
		workerBody   string
		paired       bool // registered with a plain-HTTP endpoint that is not this Hub's own worker
		wantStatus   int
		wantBody     string
		wantCalls    int64
	}{
		{name: "relays the worker's report", status: string(StatusOnline), workerStatus: 200, workerBody: systemFixture,
			wantStatus: 200, wantBody: systemFixture, wantCalls: 1},
		{name: "unknown worker", wantStatus: 404, wantBody: "not on this Hub"},
		{name: "offline worker", status: string(StatusOffline), workerStatus: 200, workerBody: systemFixture,
			wantStatus: 503, wantBody: "offline"},
		{name: "worker without the route", status: string(StatusOnline), workerStatus: 404, workerBody: `{"error":"not found"}`,
			wantStatus: 502, wantBody: "Update muxd", wantCalls: 1},
		{name: "worker refuses", status: string(StatusOnline), workerStatus: 401, workerBody: `{"error":"unauthorized"}`,
			wantStatus: 502, wantBody: "HTTP 401", wantCalls: 1},
		{name: "worker answers garbage", status: string(StatusOnline), workerStatus: 200, workerBody: "<html>",
			wantStatus: 502, wantBody: "unreadable", wantCalls: 1},
		{name: "paired worker over plain HTTP is never called", status: string(StatusOnline), workerStatus: 200, workerBody: systemFixture,
			paired: true, wantStatus: 502, wantBody: "secure address"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			srv, calls := newSystemWorker(t, tc.workerStatus, tc.workerBody)
			if tc.status != "" {
				node := &Node{ID: "w1", Name: "Box", Token: "worker-token", Status: NodeStatus(tc.status)}
				if tc.paired {
					node.Endpoint = srv.URL
				} else {
					u, _ := url.Parse(srv.URL)
					node.Host = u.Hostname()
					node.Port = atoiOrZero(u.Port())
				}
				h.nodes[node.ID] = node
			}
			w := httptest.NewRecorder()
			h.handleNodeSystem(w, systemRequest("w1"))
			if w.Code != tc.wantStatus || !strings.Contains(w.Body.String(), tc.wantBody) {
				t.Fatalf("got HTTP %d %s, want %d containing %q", w.Code, w.Body, tc.wantStatus, tc.wantBody)
			}
			if got := calls.Load(); got != tc.wantCalls {
				t.Fatalf("worker got %d requests, want %d", got, tc.wantCalls)
			}
			if w.Code == http.StatusOK && w.Header().Get("Cache-Control") != "no-store" {
				t.Error("report may be cached")
			}
		})
	}
}

func TestNodeSystemIsForAdministrators(t *testing.T) {
	f := newRoleHub(t)
	srv, calls := newSystemWorker(t, http.StatusOK, systemFixture)
	// This Hub's own worker on loopback is reached over plain HTTP.
	f.h.mu.Lock()
	f.h.nodes["local"] = &Node{ID: "local", Name: "Hub machine", Token: "worker-token", Status: StatusOnline, Endpoint: srv.URL}
	f.h.localWorkerID = "local"
	f.h.mu.Unlock()

	allowed := roleOutcome{http.StatusOK, http.StatusOK, http.StatusForbidden}
	for _, actor := range actors {
		t.Run(actor, func(t *testing.T) {
			before := calls.Load()
			got := f.get(f.browsers[actor], "/api/hub/nodes/local/system")
			if got.status != allowed.of(actor) {
				t.Fatalf("GET as %s = HTTP %d, want %d: %s", actor, got.status, allowed.of(actor), got.body)
			}
			if got.status == http.StatusOK && got.body != systemFixture {
				t.Fatalf("body = %s, want the worker's report", got.body)
			}
			if got.status == http.StatusForbidden && calls.Load() != before {
				t.Fatal("the Hub called the worker for a member")
			}
		})
	}
	t.Run("signed out", func(t *testing.T) {
		got := f.get(f.browser(), "/api/hub/nodes/local/system")
		if got.status == http.StatusOK {
			t.Fatalf("signed-out browser got the report: %s", got.body)
		}
	})
}
