// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

const (
	testBotToken = "xoxb-secret-bot-1234"
	testAppToken = "xapp-secret-app-5678"
	testEmailPW  = "email-secret-pw"
)

// newAgentSecretsHub returns a Hub with an agent store and an in-memory
// secret store, plus the agent database for inspecting rows.
func newAgentSecretsHub(t *testing.T) (*Hub, *fakeAgentSecrets, *sql.DB) {
	t.Helper()
	h := newTestHub(t)
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "agents.db"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.NewFromDB(db)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	secrets := newFakeAgentSecrets()
	h.SetStore(st)
	h.agentSecrets = secrets
	return h, secrets, db
}

// assertNoSecrets fails when any test secret appears in text.
func assertNoSecrets(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range []string{testBotToken, testAppToken, testEmailPW} {
		if strings.Contains(text, secret) {
			t.Errorf("%s contains secret %q", where, secret)
		}
	}
}

// agentRows returns every text column of every agent row.
func agentRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT name, persona, channels, triggers, tool_scope, scope, channel_config FROM workers`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var all strings.Builder
	for rows.Next() {
		cols := make([]string, 7)
		ptrs := make([]any, len(cols))
		for i := range cols {
			ptrs[i] = &cols[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		all.WriteString(strings.Join(cols, "\n"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all.String()
}

func agentJSONRequest(t *testing.T, handler http.HandlerFunc, method, target, id string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, target, &payload)
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		req.SetPathValue("id", id)
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestMigrateAgentSecrets(t *testing.T) {
	h, secrets, db := newAgentSecretsHub(t)
	agents := []*domain.Worker{
		{ID: "plain", Name: "Plain", Role: "agent", ChannelConfig: `{"email":{"address":"a@example.com","imap_host":"imap","password":"` + testEmailPW + `"},"slack":{"app_token":"` + testAppToken + `","bot_token":"` + testBotToken + `","channel":"#dev"}}`},
		{ID: "partial", Name: "Partial", Role: "agent", ChannelConfig: `{"slack":{"app_token":"partial-app","bot_token":"partial-bot"}}`},
		{ID: "broken", Name: "Broken", Role: "agent", ChannelConfig: `{"slack":`},
		{ID: "done", Name: "Done", Role: "agent", ChannelConfig: `{"slack":{"bot_token_saved":true}}`},
	}
	for _, a := range agents {
		a.Channels, a.Triggers, a.ToolScope, a.Scope, a.ReviewMode, a.Status = "[]", "[]", "[]", "{}", "auto", "idle"
		if err := h.store.CreateWorker(a); err != nil {
			t.Fatal(err)
		}
	}
	secrets.failSet[agentSecretUser("partial", slackAppToken)] = true

	h.migrateAgentSecrets()

	want := map[string]string{
		"plain":   `{"email":{"address":"a@example.com","imap_host":"imap","password_saved":true},"slack":{"app_token_saved":true,"bot_token_saved":true,"channel":"#dev"}}`,
		"partial": `{"slack":{"app_token":"partial-app","bot_token_saved":true}}`,
		"broken":  `{"slack":`,
		"done":    `{"slack":{"bot_token_saved":true}}`,
	}
	for id, config := range want {
		got, err := h.store.GetWorker(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.ChannelConfig != config {
			t.Errorf("%s config = %s, want %s", id, got.ChannelConfig, config)
		}
	}
	assertNoSecrets(t, "agent database", agentRows(t, db))
	for f, value := range map[agentSecretField]string{slackBotToken: testBotToken, slackAppToken: testAppToken, emailPassword: testEmailPW} {
		got, err := h.agentSecret(mustGetAgent(t, h, "plain"), f)
		if err != nil || got != value {
			t.Errorf("plain %s = %q, %v; want %q", f.name(), got, err, value)
		}
	}
	partial := mustGetAgent(t, h, "partial")
	for f, value := range map[agentSecretField]string{slackBotToken: "partial-bot", slackAppToken: "partial-app"} {
		if got, err := h.agentSecret(partial, f); err != nil || got != value {
			t.Errorf("partial %s = %q, %v; want %q", f.name(), got, err, value)
		}
	}

	t.Run("a store that drops values keeps the secret in the row", func(t *testing.T) {
		h, secrets, _ := newAgentSecretsHub(t)
		secrets.dropSet = true
		a := &domain.Worker{ID: "drop", Name: "Drop", Role: "agent", Channels: "[]", Triggers: "[]", ToolScope: "[]", Scope: "{}",
			ReviewMode: "auto", Status: "idle", ChannelConfig: `{"slack":{"bot_token":"kept-bot"}}`}
		if err := h.store.CreateWorker(a); err != nil {
			t.Fatal(err)
		}
		h.migrateAgentSecrets()
		if got := mustGetAgent(t, h, "drop").ChannelConfig; got != a.ChannelConfig {
			t.Fatalf("config = %s, want it unchanged", got)
		}
	})
}

func mustGetAgent(t *testing.T, h *Hub, id string) *domain.Worker {
	t.Helper()
	a, err := h.store.GetWorker(id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAgentAPIKeepsSecretsOut(t *testing.T) {
	h, secrets, db := newAgentSecretsHub(t)
	rec := agentJSONRequest(t, h.handleCreateWorker, http.MethodPost, "/api/workers", "", map[string]string{
		"name": "Reviewer", "role": "code_reviewer",
		"channel_config": `{"slack":{"bot_token":"` + testBotToken + `","app_token":"` + testAppToken + `","channel":"#dev"}}`,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	assertNoSecrets(t, "create response", rec.Body.String())
	var created struct {
		ID             string            `json:"id"`
		ChannelConfig  string            `json:"channel_config"`
		ChannelSecrets map[string]string `json:"channel_secrets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ChannelConfig != `{"slack":{"channel":"#dev"}}` || created.ChannelSecrets["slack.bot_token"] != "saved" || created.ChannelSecrets["slack.app_token"] != "saved" {
		t.Fatalf("create response config %s secrets %v", created.ChannelConfig, created.ChannelSecrets)
	}
	id := created.ID

	reads := []struct {
		name    string
		handler http.HandlerFunc
		target  string
		id      string
	}{
		{"list", h.handleListWorkers, "/api/workers", ""},
		{"get", h.handleGetWorker, "/api/workers/" + id, id},
	}
	for _, read := range reads {
		rec := agentJSONRequest(t, read.handler, http.MethodGet, read.target, read.id, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"slack.bot_token":"saved"`) {
			t.Errorf("%s: %d %s", read.name, rec.Code, rec.Body)
		}
		assertNoSecrets(t, read.name+" response", rec.Body.String())
	}

	rec = agentJSONRequest(t, h.handleUpdateWorker, http.MethodPut, "/api/workers/"+id, id, map[string]string{
		"channel_config": `{"slack":{"channel":"#new"}}`,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	assertNoSecrets(t, "update response", rec.Body.String())
	if got, _ := h.agentSecret(mustGetAgent(t, h, id), slackBotToken); got != testBotToken {
		t.Fatalf("bot token after an edit without it = %q", got)
	}
	rec = agentJSONRequest(t, h.handleUpdateWorker, http.MethodPut, "/api/workers/"+id, id, map[string]string{
		"channel_config": `{"slack":{"bot_token":"xoxb-replaced","channel":"#new"}}`,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if got, _ := h.agentSecret(mustGetAgent(t, h, id), slackBotToken); got != "xoxb-replaced" {
		t.Fatalf("bot token after replacing it = %q", got)
	}
	assertNoSecrets(t, "agent database", agentRows(t, db))
	if strings.Contains(agentRows(t, db), "xoxb-replaced") {
		t.Fatal("agent database contains the replaced token")
	}

	rec = agentJSONRequest(t, h.handleDeleteWorker, http.MethodDelete, "/api/workers/"+id, id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if n := secrets.count(); n != 0 {
		t.Fatalf("%d secrets left after deleting the agent", n)
	}
}

func TestAgentAPIRejectsInvalidChannelConfig(t *testing.T) {
	h, secrets, _ := newAgentSecretsHub(t)
	rec := agentJSONRequest(t, h.handleCreateWorker, http.MethodPost, "/api/workers", "", map[string]string{
		"name": "Reviewer", "role": "agent", "channel_config": `{"slack":`,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	workers, _ := h.store.ListWorkers()
	if len(workers) != 0 || secrets.count() != 0 {
		t.Fatalf("created %d agents and %d secrets", len(workers), secrets.count())
	}
}

func TestAgentPagesKeepSecretsOut(t *testing.T) {
	h, secrets, db := newAgentSecretsHub(t)
	rec := postWorkerForm(t, h.handleWebWorkerCreate, "/workers", url.Values{
		"name": {"Reviewer"}, "slack_bot_token": {testBotToken}, "slack_app_token": {testAppToken}, "slack_channel": {"#dev"},
	}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	workers, err := h.store.ListWorkers()
	if err != nil || len(workers) != 1 {
		t.Fatalf("agents: %d, %v", len(workers), err)
	}
	id := workers[0].ID
	assertNoSecrets(t, "agent database", agentRows(t, db))

	for _, accept := range []string{"text/html", "application/json"} {
		req := httptest.NewRequest(http.MethodGet, "/workers/"+id, nil)
		req.Header.Set("Accept", accept)
		req.SetPathValue("id", id)
		page := httptest.NewRecorder()
		h.handleWebWorkerDetail(page, req)
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "saved") {
			t.Errorf("%s detail page: %d, missing saved status", accept, page.Code)
		}
		assertNoSecrets(t, accept+" detail page", page.Body.String())
		for _, masked := range []string{"5678", "1234"} {
			if strings.Contains(page.Body.String(), "****"+masked) {
				t.Errorf("%s detail page shows a token suffix", accept)
			}
		}
	}

	rec = postWorkerForm(t, h.handleWebWorkerUpdate, "/workers/"+id+"/edit", url.Values{"slack_channel": {"#new"}}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	agent := mustGetAgent(t, h, id)
	for f, want := range map[agentSecretField]string{slackBotToken: testBotToken, slackAppToken: testAppToken} {
		if got, _ := h.agentSecret(agent, f); got != want {
			t.Errorf("%s after a blank edit = %q, want the saved one", f.name(), got)
		}
	}

	del := httptest.NewRequest(http.MethodDelete, "/workers/"+id, nil)
	del.SetPathValue("id", id)
	h.handleWebWorkerDelete(httptest.NewRecorder(), del)
	if n := secrets.count(); n != 0 {
		t.Fatalf("%d secrets left after deleting the agent", n)
	}
}

func TestAgentFormFailsWhenSecretsCannotBeSaved(t *testing.T) {
	h, secrets, _ := newAgentSecretsHub(t)
	secrets.dropSet = true
	rec := postWorkerForm(t, h.handleWebWorkerCreate, "/workers", url.Values{"name": {"Reviewer"}, "slack_bot_token": {testBotToken}}, nil)
	if rec.Code == http.StatusSeeOther {
		t.Fatal("created an agent whose token was not saved")
	}
	assertNoSecrets(t, "error page", rec.Body.String())
	if workers, _ := h.store.ListWorkers(); len(workers) != 0 {
		t.Fatalf("created %d agents", len(workers))
	}
}
