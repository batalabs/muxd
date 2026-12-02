// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

func TestWorkerCanSwitchToAnyNode(t *testing.T) {
	h := newTestHub(t)
	h.SetStore(store.NewStoreWithDB(h.db))
	err := h.store.CreateWorker(&domain.Worker{ID: "worker", Name: "fixture", Role: "test", NodeID: "previous"})
	if err != nil {
		t.Fatal(err)
	}
	routes := http.NewServeMux()
	h.registerRoutes(routes)
	req := httptest.NewRequest(http.MethodPost, "/workers/worker/edit", strings.NewReader("node_id="))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "hub_token", Value: h.token})
	response := httptest.NewRecorder()
	routes.ServeHTTP(response, req)
	updated, err := h.store.GetWorker("worker")
	if response.Code != http.StatusSeeOther || err != nil || updated.NodeID != "" {
		t.Fatalf("the assignment was not cleared, HTTP %d, error %v", response.Code, err)
	}
}
