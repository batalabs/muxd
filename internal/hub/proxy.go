// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

func (h *Hub) handleProxy(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("nodeID")
	path := r.PathValue("path")
	if path == "api/local" || strings.HasPrefix(path, "api/local/") {
		http.NotFound(w, r)
		return
	}

	if r.Method == http.MethodPost && path == "api/qrcode/regenerate" {
		writeHubJSON(w, http.StatusConflict, map[string]string{"error": "node token rotation is unavailable through the Hub"})
		return
	}

	node := h.getNode(nodeID)
	if node == nil || (h.accounts != nil && node.Endpoint != "") {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	if node.Status != StatusOnline {
		writeHubJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "node is offline"})
		return
	}

	target, err := url.Parse(node.origin())
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid node address"})
		return
	}
	if r.Method != http.MethodGet && !bufferProxiedBody(w, r, maxProxiedSubmitBody) {
		return
	}

	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.URL.Path = "/" + path
			// Drop any ?token= parameter so no credential in the query reaches the node.
			query := r.URL.Query()
			query.Del("token")
			req.URL.RawQuery = query.Encode()
			req.Host = target.Host
			// Replace hub token with node's daemon token
			req.Header.Set("Authorization", "Bearer "+node.Token)
		},
	}
	proxy.ServeHTTP(w, r)
}
