// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// Worker CRUD Handlers
// ---------------------------------------------------------------------------

func (h *Hub) handleCreateWorker(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string `json:"name"`
		Role          string `json:"role"`
		Persona       string `json:"persona"`
		Channels      string `json:"channels"`
		Triggers      string `json:"triggers"`
		ToolScope     string `json:"tool_scope"`
		Scope         string `json:"scope"`
		ReviewMode    string `json:"review_mode"`
		ChannelConfig string `json:"channel_config"`
		NodeID        string `json:"node_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	if strings.TrimSpace(req.Role) == "" {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "role is required"})
		return
	}

	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate secret"})
		return
	}
	webhookSecret := hex.EncodeToString(secretBytes)

	if req.ReviewMode == "" {
		req.ReviewMode = "auto"
	}
	if req.Triggers == "" {
		req.Triggers = "[]"
	}
	if req.ToolScope == "" {
		req.ToolScope = "[]"
	}
	if req.Channels == "" {
		req.Channels = "[]"
	}
	if req.Scope == "" {
		req.Scope = "{}"
	}
	if req.Persona == "" {
		req.Persona = defaultPersona(req.Role)
	}
	id := domain.NewUUID()
	channelConfig, err := h.saveAgentChannelConfig(id, req.ChannelConfig, "")
	if err != nil {
		h.discardAgentSecrets(id)
		h.writeAgentConfigError(w, id, err)
		return
	}

	channelConfig, err = h.saveAgentWebhookSecret(id, channelConfig, webhookSecret)
	if err != nil {
		h.discardAgentSecrets(id)
		h.writeAgentConfigError(w, id, err)
		return
	}

	worker := &domain.Worker{
		ID:            id,
		Name:          strings.TrimSpace(req.Name),
		Role:          strings.TrimSpace(req.Role),
		Persona:       req.Persona,
		Channels:      req.Channels,
		Triggers:      req.Triggers,
		ToolScope:     req.ToolScope,
		Scope:         req.Scope,
		ReviewMode:    req.ReviewMode,
		NodeID:        req.NodeID,
		Status:        "idle",
		ChannelConfig: channelConfig,
	}

	if err := h.createAgent(worker); err != nil {
		h.discardAgentSecrets(id)
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.refreshAgentChannel(id)

	h.logf("worker created id=%s name=%s role=%s", worker.ID, worker.Name, worker.Role)

	type response struct {
		agentView
		WebhookSecret string `json:"webhook_secret"`
	}
	writeHubJSON(w, http.StatusOK, &response{agentView: newAgentView(worker), WebhookSecret: webhookSecret})
}

func (h *Hub) handleGetWorker(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	worker, err := h.store.GetWorker(id)
	if err != nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "worker not found"})
		return
	}
	writeHubJSON(w, http.StatusOK, newAgentView(worker))
}

func (h *Hub) handleUpdateWorker(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	worker, err := h.store.GetWorker(id)
	if err != nil {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "worker not found"})
		return
	}

	var req struct {
		Name          string `json:"name"`
		Role          string `json:"role"`
		Persona       string `json:"persona"`
		Channels      string `json:"channels"`
		Triggers      string `json:"triggers"`
		ToolScope     string `json:"tool_scope"`
		Scope         string `json:"scope"`
		ReviewMode    string `json:"review_mode"`
		ChannelConfig string `json:"channel_config"`
		NodeID        string `json:"node_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if req.Name != "" {
		worker.Name = strings.TrimSpace(req.Name)
	}
	if req.Role != "" {
		worker.Role = strings.TrimSpace(req.Role)
	}
	if req.Persona != "" {
		worker.Persona = req.Persona
	}
	if req.Channels != "" {
		worker.Channels = req.Channels
	}
	if req.Triggers != "" {
		worker.Triggers = req.Triggers
	}
	if req.ToolScope != "" {
		worker.ToolScope = req.ToolScope
	}
	if req.Scope != "" {
		worker.Scope = req.Scope
	}
	if req.ReviewMode != "" {
		worker.ReviewMode = req.ReviewMode
	}
	if req.ChannelConfig != "" {
		channelConfig, err := h.saveAgentChannelConfig(worker.ID, req.ChannelConfig, worker.ChannelConfig)
		if err != nil {
			h.writeAgentConfigError(w, worker.ID, err)
			return
		}
		worker.ChannelConfig = channelConfig
	}
	if req.NodeID != "" {
		worker.NodeID = req.NodeID
	}

	if err := h.store.UpdateWorker(worker); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	h.refreshAgentChannel(worker.ID)
	h.logf("worker updated id=%s name=%s", worker.ID, worker.Name)
	writeHubJSON(w, http.StatusOK, newAgentView(worker))
}

func (h *Hub) handleListWorkers(w http.ResponseWriter, _ *http.Request) {
	workers, err := h.store.ListWorkers()
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	views := make([]agentView, len(workers))
	for i := range workers {
		views[i] = newAgentView(&workers[i])
	}
	writeHubJSON(w, http.StatusOK, views)
}

func (h *Hub) handleDeleteWorker(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.DeleteWorker(id); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.forgetAgent(id)
	h.logf("worker deleted id=%s", id)
	writeHubJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---------------------------------------------------------------------------
// Worker Activity Handlers
// ---------------------------------------------------------------------------

func (h *Hub) handleListWorkerActivity(w http.ResponseWriter, r *http.Request) {
	workerID := r.PathValue("id")
	limitStr := r.URL.Query().Get("limit")
	limit := 50
	if limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
			limit = n
		}
	}
	activities, err := h.store.ListWorkerActivity(workerID, limit)
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if activities == nil {
		activities = []domain.WorkerActivity{}
	}
	writeHubJSON(w, http.StatusOK, activities)
}

func (h *Hub) handleApproveActivity(w http.ResponseWriter, r *http.Request) {
	activityID := r.PathValue("activityId")
	if err := h.store.UpdateWorkerActivityStatus(activityID, "approved"); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeHubJSON(w, http.StatusOK, map[string]string{"status": "approved"})
}

func (h *Hub) handleRejectActivity(w http.ResponseWriter, r *http.Request) {
	activityID := r.PathValue("activityId")
	if err := h.store.UpdateWorkerActivityStatus(activityID, "rejected"); err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeHubJSON(w, http.StatusOK, map[string]string{"status": "rejected"})
}

// ---------------------------------------------------------------------------
// GitHub Webhook Handler (backup trigger for workers)
// ---------------------------------------------------------------------------

// handleGitHubWebhook receives GitHub webhook events and routes them to
// workers as synthetic channel messages through the channel router.
// This is a backup trigger — the primary path is through Slack/email channels.
func (h *Hub) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeHubJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "store not configured"})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeHubJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": msgBodyTooLarge})
		return
	}
	if err != nil {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read body"})
		return
	}

	// Find a worker that handles code reviews
	worker, err := h.store.FindWorkerByRole("code_reviewer")
	if err != nil {
		writeHubJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}

	secret, err := h.agentSecret(worker, webhookSecretField)
	if err != nil {
		// Fail closed: an unreadable secret verifies nothing.
		h.warnf("agent %s: %v", worker.ID, err)
		secret = ""
	}
	sig := r.Header.Get("X-Hub-Signature-256")
	if !verifyGitHubSignature(body, sig, secret) {
		writeHubJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid signature"})
		return
	}

	event := r.Header.Get("X-GitHub-Event")
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}

	action, _ := payload["action"].(string)
	prNumber := 0
	if n, ok := payload["number"].(float64); ok {
		prNumber = int(n)
	}
	var repo, author, title string
	if rp, ok := payload["repository"].(map[string]any); ok {
		repo, _ = rp["full_name"].(string)
	}
	if pr, ok := payload["pull_request"].(map[string]any); ok {
		if u, ok := pr["user"].(map[string]any); ok {
			author, _ = u["login"].(string)
		}
		title, _ = pr["title"].(string)
	}

	if event != "pull_request" || (action != "opened" && action != "synchronize") {
		writeHubJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}

	h.logf("webhook: PR #%d opened in %s by %s", prNumber, repo, author)

	// Build a synthetic prompt from the webhook payload
	prompt := fmt.Sprintf("A new pull request was opened and needs your review:\n\n"+
		"**PR #%d**: %s\n**Repo**: %s\n**Author**: %s\n\n"+
		"Please review this pull request using the GitHub tools available to you.",
		prNumber, title, repo, author)

	// Route through the channel router if available, otherwise dispatch directly
	if h.router != nil {
		msg := ChannelMessage{
			ChannelType: "webhook",
			From:        "github",
			FromName:    "GitHub",
			WorkerID:    worker.ID,
			Body:        prompt,
			IsDM:        true,
			Metadata: map[string]string{
				"channel_name": "github-webhook",
				"repo":         repo,
				"pr_number":    fmt.Sprintf("%d", prNumber),
			},
			Timestamp: time.Now(),
		}
		go h.router.handleInbound(context.Background(), noopChannel{}, msg)
	}

	writeHubJSON(w, http.StatusOK, map[string]any{
		"status":    "processing",
		"worker_id": worker.ID,
		"pr_number": prNumber,
		"repo":      repo,
	})
}

// noopChannel is a minimal Channel implementation used when routing webhook
// events through the channel router. Responses from webhooks are logged as
// activity rather than sent back through a channel.
type noopChannel struct{}

func (noopChannel) Type() string { return "webhook" }
func (noopChannel) Start(_ context.Context) (<-chan ChannelMessage, error) {
	ch := make(chan ChannelMessage)
	close(ch)
	return ch, nil
}
func (noopChannel) Send(_ context.Context, msg ChannelMessage) error {
	// Webhook responses are already logged as activity by the router
	return nil
}
func (noopChannel) Stop() {}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// maxWebhookBody bounds an unauthenticated webhook body, which is read
// before its signature can be checked. Pull request events are far smaller.
const maxWebhookBody = 5 << 20

// verifyGitHubSignature fails closed: an agent without a webhook secret
// (agents created on the dashboard have none) accepts no webhook.
func verifyGitHubSignature(body []byte, signature, secret string) bool {
	if secret == "" || signature == "" {
		return false
	}
	if !strings.HasPrefix(signature, "sha256=") {
		return false
	}
	sigBytes, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	return hmac.Equal(sigBytes, expected)
}

func defaultPersona(role string) string {
	personas := map[string]string{
		"code_reviewer": `You are a senior code reviewer. Your job is to review pull requests thoroughly and constructively.

## Review Criteria
1. **Correctness** — Does the code do what it claims? Any bugs?
2. **Security** — SQL injection, XSS, auth issues, secrets in code
3. **Performance** — N+1 queries, unnecessary allocations, hot paths
4. **Style** — Does it follow the project conventions?
5. **Tests** — Are there tests? Do they cover edge cases?
6. **Design** — Is the abstraction right? Over-engineered? Under-engineered?

## Output Format
For each issue found:
- File and line range
- Severity: critical / warning / suggestion
- Explanation
- Suggested fix (code snippet)

End with a summary: approve / request changes / comment

Be direct but kind. Assume the author is smart and well-intentioned.`,
	}
	if p, ok := personas[role]; ok {
		return p
	}
	return fmt.Sprintf("You are a helpful AI worker with the role of %s. Do your job thoroughly and professionally.", role)
}
