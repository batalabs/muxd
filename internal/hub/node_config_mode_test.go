// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// newConfigWorker serves a worker's /api/config and counts the config
// requests the Hub sends it.
func newConfigWorker(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/config" {
			writeHubJSON(w, http.StatusOK, []any{})
			return
		}
		calls.Add(1)
		if r.Method == http.MethodGet {
			writeHubJSON(w, http.StatusOK, map[string]string{"model": "claude-test", "anthropic_api_key": "****abcd", "daemon_bind_address": "0.0.0.0"})
			return
		}
		writeHubJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func nodeConfigRequest(method, nodeID string, form url.Values) *http.Request {
	req := httptest.NewRequest(method, "/nodes/"+nodeID+"/config", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetPathValue("id", nodeID)
	return req
}

func TestNodeConfigPageByHubMode(t *testing.T) {
	tests := []struct {
		name        string
		accountMode bool
		wantOffered bool
	}{
		{name: "the built-in local Hub configures its own worker", accountMode: false, wantOffered: true},
		{name: "a shared Hub does not offer an enrolled worker's config", accountMode: true, wantOffered: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			srv, calls := newConfigWorker(t)
			node := &Node{ID: "w1", Name: "Laptop", Token: "worker-token", Status: StatusOnline, Provider: "anthropic", Model: "claude-test"}
			if tc.accountMode {
				h.local = false
				h.accounts = &hubAccounts{origin: "https://hub.example", host: "hub.example"}
				node.Endpoint = srv.URL
			} else {
				u, _ := url.Parse(srv.URL)
				node.Host = u.Hostname()
				_, port, _ := strings.Cut(u.Host, ":")
				node.Port = atoiOrZero(port)
			}
			h.nodes[node.ID] = node

			get := httptest.NewRecorder()
			h.handleWebNodeConfig(get, nodeConfigRequest(http.MethodGet, "w1", nil))
			save := httptest.NewRecorder()
			h.handleWebNodeConfigSave(save, nodeConfigRequest(http.MethodPost, "w1", url.Values{
				"anthropic_api_key": {"sk-new"}, "daemon_bind_address": {"0.0.0.0"},
			}))
			detail := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/nodes/w1", nil)
			req.Header.Set("Accept", "application/json")
			req.SetPathValue("id", "w1")
			h.handleWebNodeDetail(detail, req)
			var page struct {
				Configurable bool
				Node         struct{ Model, Provider, Status string }
			}
			if err := json.Unmarshal(detail.Body.Bytes(), &page); err != nil {
				t.Fatalf("detail page: %v: %s", err, detail.Body)
			}
			if page.Node.Model != "claude-test" || page.Node.Provider != "anthropic" || page.Node.Status != "online" {
				t.Errorf("detail page node = %+v, want model, provider and status", page.Node)
			}
			if page.Configurable != tc.wantOffered {
				t.Errorf("Configurable = %v, want %v", page.Configurable, tc.wantOffered)
			}

			if tc.wantOffered {
				if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "claude-test") {
					t.Fatalf("config page: %d %s", get.Code, get.Body)
				}
				if save.Code != http.StatusSeeOther {
					t.Fatalf("save: %d %s", save.Code, save.Body)
				}
				if calls.Load() != 3 {
					t.Fatalf("worker received %d requests, want a read and two writes", calls.Load())
				}
				return
			}
			if get.Code != http.StatusNotFound || save.Code != http.StatusNotFound {
				t.Fatalf("config page %d, save %d; want 404 for both", get.Code, save.Code)
			}
			if strings.Contains(get.Body.String(), "abcd") {
				t.Fatal("config page shows a key suffix")
			}
			if calls.Load() != 0 {
				t.Fatalf("Hub sent the worker %d config requests", calls.Load())
			}
		})
	}
}

func atoiOrZero(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
