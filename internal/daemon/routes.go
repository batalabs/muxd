// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/batalabs/muxd/internal/codex"
)

func (s *Server) registerRoutes(mux *http.ServeMux) {
	s.registerLocalRunRoutes(mux)
	s.registerMCPTrustRoutes(mux)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/qrcode", s.withOwnerAuth(s.handleQRCode))
	mux.HandleFunc("POST /api/qrcode/regenerate", s.withOwnerAuth(s.handleRegenerateToken))
	mux.HandleFunc("POST /api/sessions", s.withAuth(s.handleCreateSession))
	mux.HandleFunc("GET /api/sessions/{id}", s.withAuth(s.handleGetSession))
	mux.HandleFunc("DELETE /api/sessions/{id}", s.withAuth(s.handleDeleteSession))
	mux.HandleFunc("GET /api/sessions", s.withAuth(s.handleListSessions))
	mux.HandleFunc("POST /api/sessions/{id}/star", s.withAuth(s.handleToggleStar))
	mux.HandleFunc("GET /api/sessions/starred", s.withAuth(s.handleListStarred))
	mux.HandleFunc("POST /api/sessions/{id}/submit", s.withAuthLimit(maxSubmitBody, s.handleSubmit))
	mux.HandleFunc("GET /api/sessions/{id}/submissions/{key}", s.withAuth(s.handleSubmitStatus))
	mux.HandleFunc("POST /api/sessions/{id}/cancel", s.withAuth(s.handleCancel))
	mux.HandleFunc("POST /api/sessions/{id}/undo", s.withAuth(s.handleRestoreWorktree))
	mux.HandleFunc("POST /api/sessions/{id}/redo", s.withAuth(s.handleRestoreWorktree))
	mux.HandleFunc("POST /api/sessions/{id}/ask-response", s.withAuth(s.handleAskResponse))
	mux.HandleFunc("POST /api/sessions/{id}/permissions", s.withAuth(s.handleSessionPermissions))
	mux.HandleFunc("GET /api/sessions/{id}/messages", s.withAuth(s.handleGetMessages))
	mux.HandleFunc("GET /api/sessions/{id}/events", s.withAuth(s.handleSessionEvents))
	mux.HandleFunc("POST /api/sessions/{id}/model", s.withAuth(s.handleSetModel))
	mux.HandleFunc("POST /api/sessions/{id}/title", s.withAuth(s.handleSetTitle))
	mux.HandleFunc("POST /api/sessions/{id}/tags", s.withAuth(s.handleSetTags))
	mux.HandleFunc("POST /api/sessions/{id}/branch", s.withAuth(s.handleBranch))
	mux.HandleFunc("POST /api/config", s.withOwnerAuth(s.handleSetConfig))
	mux.HandleFunc("GET /api/config", s.withOwnerAuth(s.handleGetConfig))
	mux.HandleFunc("GET /api/system", s.withAuth(s.handleSystem))
	mux.HandleFunc("POST /api/model/reload", s.withAuth(s.handleReloadModel))
	mux.HandleFunc("GET /api/mobile/config", s.withAuth(s.handleMobileConfig))
	mux.HandleFunc("GET /api/mcp/tools", s.withAuth(s.handleMCPTools))
	mux.HandleFunc("POST /api/sessions/{id}/consult", s.withAuthLimit(maxLargeBody, s.handleConsult))
	mux.HandleFunc("POST /api/sessions/{id}/suggest", s.withAuth(s.handleSuggest))
	mux.HandleFunc("GET /api/sessions/{id}/status", s.withAuth(s.handleSessionStatus))
	mux.HandleFunc("GET /api/fs/list", s.withAuth(s.handleFSList))
	mux.HandleFunc("GET /api/fs/download", s.withAuth(s.handleFSDownload))
	mux.HandleFunc("POST /api/fs/upload", s.withAuthLimit(maxLargeBody, s.handleFSUpload))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{
		"status": "ok",
		"pid":    os.Getpid(),
		"port":   s.port,
	}
	if s.modelLabel != "" {
		resp["model"] = s.modelLabel
	}
	if s.provider != nil {
		resp["provider"] = s.provider.Name()
	}
	engines := []string{}
	if s.provider != nil {
		engines = append(engines, "native")
	}
	if s.localRunToken != "" && codex.Available() {
		engines = append(engines, "codex")
	}
	resp["engines"] = engines
	writeJSON(w, http.StatusOK, resp)
}

func authorizationToken(r *http.Request) string {
	got := strings.TrimSpace(r.Header.Get("Authorization"))
	return strings.TrimSpace(strings.TrimPrefix(got, "Bearer "))
}

// Request body limits. Uploads carry up to 25MB of base64 file data, and
// submissions carry base64 images and PDFs; everything else is small JSON.
const (
	maxRequestBody = 1 << 20
	maxLargeBody   = 64 << 20
	// maxSubmitBody caps one message, including its base64 images. It
	// matches the shared Hub's cap on proxied submits (maxProxiedSubmitBody),
	// so a message behaves the same with or without a Hub.
	maxSubmitBody = 20 << 20
)

// submitTooLargeMessage explains a refused message to the person who sent it.
const submitTooLargeMessage = "message too large: a message, including images, can be at most 20 MiB. Send fewer or smaller images, or attach large text as a file."

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return s.withAuthLimit(maxRequestBody, next)
}

// withAuthLimit requires the bearer token and caps the request body at limit bytes.
func (s *Server) withAuthLimit(limit int64, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, _ := s.authorize(authorizationToken(r)); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		fmt.Fprintf(os.Stderr, "worker: write json response: %v\n", err)
	}
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(b))
	flusher.Flush()
}
