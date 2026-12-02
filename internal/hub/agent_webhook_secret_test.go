// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

const testWebhookSecret = "hook-secret-9f8e7d"

func postGitHubWebhook(t *testing.T, h *Hub, secret string) int {
	t.Helper()
	body := []byte(`{"action":"opened","number":7,"repository":{"full_name":"o/r"},"pull_request":{"title":"t","user":{"login":"u"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(body))
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-Hub-Signature-256", githubSignature(body, secret))
	rec := httptest.NewRecorder()
	h.handleGitHubWebhook(rec, req)
	return rec.Code
}

func createReviewer(t *testing.T, h *Hub, id, columnSecret, channelConfig string) {
	t.Helper()
	if err := h.store.CreateWorker(&domain.Worker{
		ID: id, Name: id, Role: "code_reviewer", Channels: "[]", Triggers: "[]", ToolScope: "[]", Scope: "{}",
		ReviewMode: "auto", Status: "idle", WebhookSecret: columnSecret, ChannelConfig: channelConfig,
	}); err != nil {
		t.Fatal(err)
	}
}

// webhookColumn reads an agent's webhook_secret column directly.
func webhookColumn(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var column string
	if err := db.QueryRow(`SELECT webhook_secret FROM workers WHERE id = ?`, id).Scan(&column); err != nil {
		t.Fatal(err)
	}
	return column
}

func TestMigrateAgentWebhookSecret(t *testing.T) {
	h, secrets, db := newAgentSecretsHub(t)
	createReviewer(t, h, "legacy", testWebhookSecret, `{"slack":{"channel":"#dev"}}`)

	h.migrateAgentSecrets()

	agent := mustGetAgent(t, h, "legacy")
	if agent.ChannelConfig != `{"slack":{"channel":"#dev"},"webhook":{"secret_saved":true}}` {
		t.Fatalf("config = %s", agent.ChannelConfig)
	}
	if got, _ := secrets.Get(agentSecretUser("legacy", webhookSecretField)); got != testWebhookSecret {
		t.Fatalf("stored webhook secret = %q", got)
	}
	if got := webhookColumn(t, db, "legacy"); got != "" {
		t.Fatalf("webhook_secret column still holds %q", got)
	}
	if code := postGitHubWebhook(t, h, testWebhookSecret); code != http.StatusOK {
		t.Fatalf("signed webhook after migration: %d", code)
	}

	t.Run("clears a column an earlier migration left behind", func(t *testing.T) {
		h, secrets, db := newAgentSecretsHub(t)
		createReviewer(t, h, "marked", testWebhookSecret, `{"webhook":{"secret_saved":true}}`)
		secrets.values[agentSecretUser("marked", webhookSecretField)] = testWebhookSecret
		h.migrateAgentSecrets()
		if got := webhookColumn(t, db, "marked"); got != "" {
			t.Fatalf("webhook_secret column still holds %q", got)
		}
		if code := postGitHubWebhook(t, h, testWebhookSecret); code != http.StatusOK {
			t.Fatalf("signed webhook: %d", code)
		}
	})

	t.Run("re-saves a marked secret missing from the store before clearing", func(t *testing.T) {
		h, secrets, db := newAgentSecretsHub(t)
		createReviewer(t, h, "lost", testWebhookSecret, `{"webhook":{"secret_saved":true}}`)
		h.migrateAgentSecrets()
		if got, _ := secrets.Get(agentSecretUser("lost", webhookSecretField)); got != testWebhookSecret {
			t.Fatalf("stored webhook secret = %q", got)
		}
		if got := webhookColumn(t, db, "lost"); got != "" {
			t.Fatalf("webhook_secret column still holds %q", got)
		}
	})

	t.Run("a failed write keeps using the row", func(t *testing.T) {
		h, secrets, db := newAgentSecretsHub(t)
		secrets.failSet[agentSecretUser("stuck", webhookSecretField)] = true
		createReviewer(t, h, "stuck", testWebhookSecret, `{}`)
		h.migrateAgentSecrets()
		if got := mustGetAgent(t, h, "stuck").ChannelConfig; got != `{}` {
			t.Fatalf("config = %s, want it unchanged", got)
		}
		if got := webhookColumn(t, db, "stuck"); got != testWebhookSecret {
			t.Fatalf("webhook_secret column = %q, want it kept", got)
		}
		if code := postGitHubWebhook(t, h, testWebhookSecret); code != http.StatusOK {
			t.Fatalf("signed webhook: %d", code)
		}
	})
}

func TestAgentAPIWebhookSecret(t *testing.T) {
	h, secrets, db := newAgentSecretsHub(t)
	rec := agentJSONRequest(t, h.handleCreateWorker, http.MethodPost, "/api/workers", "", map[string]string{
		"name": "Reviewer", "role": "code_reviewer",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		ID             string            `json:"id"`
		WebhookSecret  string            `json:"webhook_secret"`
		ChannelSecrets map[string]string `json:"channel_secrets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.WebhookSecret == "" || created.ChannelSecrets["webhook.secret"] != "saved" {
		t.Fatalf("create response: %s", rec.Body)
	}
	if mustGetAgent(t, h, created.ID).WebhookSecret != "" || strings.Contains(agentRows(t, db), created.WebhookSecret) {
		t.Fatal("agent database holds the webhook secret")
	}
	if column := webhookColumn(t, db, created.ID); column != "" {
		t.Fatalf("webhook_secret column = %q", column)
	}
	if got, _ := secrets.Get(agentSecretUser(created.ID, webhookSecretField)); got != created.WebhookSecret {
		t.Fatal("webhook secret not in the credential store")
	}
	list := agentJSONRequest(t, h.handleListWorkers, http.MethodGet, "/api/workers", "", nil)
	if strings.Contains(list.Body.String(), created.WebhookSecret) || !strings.Contains(list.Body.String(), `"webhook.secret":"saved"`) {
		t.Fatalf("list: %s", list.Body)
	}
	if code := postGitHubWebhook(t, h, created.WebhookSecret); code != http.StatusOK {
		t.Fatalf("signed webhook: %d", code)
	}
	for _, accept := range []string{"text/html", "application/json"} {
		req := httptest.NewRequest(http.MethodGet, "/workers/"+created.ID, nil)
		req.Header.Set("Accept", accept)
		req.SetPathValue("id", created.ID)
		page := httptest.NewRecorder()
		h.handleWebWorkerDetail(page, req)
		if strings.Contains(page.Body.String(), created.WebhookSecret) {
			t.Fatalf("%s detail page shows the webhook secret", accept)
		}
		if accept == "application/json" && !strings.Contains(page.Body.String(), `"WebhookSecret":"saved"`) {
			t.Fatalf("detail payload: %s", page.Body)
		}
	}
	agentJSONRequest(t, h.handleDeleteWorker, http.MethodDelete, "/api/workers/"+created.ID, created.ID, nil)
	if n := secrets.count(); n != 0 {
		t.Fatalf("%d secrets left after delete", n)
	}
}

func TestGitHubWebhookFailsClosed(t *testing.T) {
	tests := []struct {
		name   string
		config string
		setup  func(*fakeAgentSecrets)
		sign   string
	}{
		{name: "no secret saved", config: `{}`, sign: ""},
		{name: "marker without a stored secret", config: `{"webhook":{"secret_saved":true}}`, sign: ""},
		{name: "wrong signature", config: `{"webhook":{"secret_saved":true}}`, sign: "guess",
			setup: func(s *fakeAgentSecrets) { s.values[agentSecretUser("r1", webhookSecretField)] = testWebhookSecret }},
		{name: "credential store error", config: `{"webhook":{"secret_saved":true}}`, sign: testWebhookSecret,
			setup: func(s *fakeAgentSecrets) { s.getErr = errors.New("locked") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, secrets, _ := newAgentSecretsHub(t)
			if tc.setup != nil {
				tc.setup(secrets)
			}
			createReviewer(t, h, "r1", "", tc.config)
			if code := postGitHubWebhook(t, h, tc.sign); code != http.StatusUnauthorized {
				t.Fatalf("status %d, want 401", code)
			}
		})
	}
}

func TestAgentWebhookSecretStatus(t *testing.T) {
	tests := []struct {
		name   string
		agent  domain.Worker
		status string
	}{
		{name: "saved in the credential store", agent: domain.Worker{ChannelConfig: `{"webhook":{"secret_saved":true}}`}, status: "saved"},
		{name: "not yet moved from the row", agent: domain.Worker{WebhookSecret: "x", ChannelConfig: `{}`}, status: "saved"},
		{name: "none", agent: domain.Worker{ChannelConfig: `{}`}, status: "not set"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := newAgentView(&tc.agent).ChannelSecrets["webhook.secret"]; got != tc.status {
				t.Fatalf("status = %q, want %q", got, tc.status)
			}
		})
	}
}

func TestCreateAgentKeepsWebhookColumnEmpty(t *testing.T) {
	h, _, db := newAgentSecretsHub(t)
	agent := &domain.Worker{ID: "c1", Name: "c1", Role: "agent", Channels: "[]", Triggers: "[]", ToolScope: "[]", Scope: "{}",
		ReviewMode: "auto", Status: "idle", WebhookSecret: "must-not-land", ChannelConfig: "{}"}
	if err := h.createAgent(agent); err != nil {
		t.Fatal(err)
	}
	if got := webhookColumn(t, db, "c1"); got != "" {
		t.Fatalf("webhook_secret column = %q", got)
	}
}
