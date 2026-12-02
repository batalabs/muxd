// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// nodeSystemTimeout covers the worker's first reading, which takes two
	// samples, and its GPU query.
	nodeSystemTimeout = 8 * time.Second
	// maxNodeSystemBody bounds what the Hub relays from a worker.
	maxNodeSystemBody = 1 << 20
)

// workerOrigin is the base URL the Hub calls a worker at. A paired or
// same-machine worker is only ever contacted at an HTTPS endpoint, or this
// Hub's own worker on loopback; see workerTarget.
func (h *Hub) workerOrigin(node *Node) (string, error) {
	if node.Endpoint == "" {
		return node.origin(), nil
	}
	target, err := h.workerTarget(node)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(target.String(), "/"), nil
}

// handleNodeSystem relays a worker's GET /api/system, the machine details
// and live figures on its dashboard page. Like every dashboard route it is
// for the owner and admins only.
func (h *Hub) handleNodeSystem(w http.ResponseWriter, r *http.Request) {
	node := h.getNode(r.PathValue("id"))
	if node == nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "This worker is not on this Hub."})
		return
	}
	if node.Status != StatusOnline {
		writeHubJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "This worker is offline."})
		return
	}
	origin, err := h.workerOrigin(node)
	if err != nil {
		h.logf("worker %s machine details: %v", node.ID, err)
		writeHubJSON(w, http.StatusBadGateway, map[string]string{"error": "This worker has no secure address the Hub can reach."})
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, origin+"/api/system", nil)
	if err != nil {
		writeHubJSON(w, http.StatusBadGateway, map[string]string{"error": "Could not reach this worker."})
		return
	}
	req.Header.Set("Authorization", "Bearer "+node.Token)
	resp, err := h.workerClient(nodeSystemTimeout).Do(req)
	if err != nil {
		h.logf("worker %s machine details: %v", node.ID, err)
		writeHubJSON(w, http.StatusBadGateway, map[string]string{"error": "Could not reach this worker."})
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxNodeSystemBody+1))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		writeHubJSON(w, http.StatusBadGateway, map[string]string{"error": "This worker's muxd does not report machine details. Update muxd on it to see them."})
		return
	case resp.StatusCode != http.StatusOK:
		writeHubJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("The worker refused the request (HTTP %d).", resp.StatusCode)})
		return
	case err != nil || len(body) > maxNodeSystemBody || !json.Valid(body):
		writeHubJSON(w, http.StatusBadGateway, map[string]string{"error": "The worker sent an unreadable answer."})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		h.logf("worker %s machine details: writing response: %v", node.ID, err)
	}
}
