// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

func newWorkerPagesHub(t *testing.T) *Hub {
	t.Helper()
	h := newTestHub(t)
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "workers.db"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.NewFromDB(db)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h.SetStore(st)
	h.agentSecrets = newFakeAgentSecrets()
	return h
}

func postWorkerForm(t *testing.T, handler http.HandlerFunc, target string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if id, ok := strings.CutPrefix(target, "/workers/"); ok {
		req.SetPathValue("id", strings.TrimSuffix(id, "/edit"))
	}
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestHandleWebWorkerCreate(t *testing.T) {
	full := url.Values{
		"name": {"Reviewer"}, "persona": {"Be brief"}, "node_id": {"node-1"},
		"channels": {" slack, ,email "}, "allowed_tools": {"grep, file_read"},
		"allowed_repos": {"a/b, c/d"}, "max_tokens": {"100"}, "max_cost": {"1.5"}, "max_iters": {"3"},
		"slack_bot_token": {"xoxb"}, "slack_channel": {"#dev"},
		"email_address": {"bot@example.com"}, "email_password": {"pw"}, "email_imap_host": {"imap.example.com"},
	}
	tests := []struct {
		name         string
		form         url.Values
		headers      map[string]string
		wantStatus   int
		wantLocation string
		wantHX       string
		want         *domain.Worker
		wantBody     string
	}{
		{
			name: "stores every parsed field and redirects", form: full,
			wantStatus: http.StatusSeeOther, wantLocation: "/workers",
			want: &domain.Worker{
				Name: "Reviewer", Role: "agent", Persona: "Be brief", ReviewMode: "auto", NodeID: "node-1",
				Channels: `["slack","email"]`, ToolScope: `["grep","file_read"]`,
				Scope:         `{"max_cost_per_day":1.5,"max_iterations":3,"max_tokens_per_turn":100,"repos":["a/b","c/d"]}`,
				Triggers:      "[]",
				Status:        "active",
				ChannelConfig: `{"slack":{"bot_token_saved":true,"channel":"#dev"}}`,
			},
		},
		{
			name: "defaults empty optional fields", form: url.Values{"name": {"Bare"}, "role": {"triage"}, "review_mode": {"review_first"}},
			headers:    map[string]string{"HX-Request": "true"},
			wantStatus: http.StatusOK, wantHX: "/workers",
			want: &domain.Worker{
				Name: "Bare", Role: "triage", ReviewMode: "review_first",
				Channels: "null", ToolScope: "null", Scope: "{}", Triggers: "[]", Status: "active", ChannelConfig: "{}",
			},
		},
		{
			name: "re-renders the list when the name is missing", form: url.Values{"role": {"triage"}},
			headers:    map[string]string{"Accept": "application/json"},
			wantStatus: http.StatusOK, wantBody: "Agent name is required",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newWorkerPagesHub(t)
			rec := postWorkerForm(t, h.handleWebWorkerCreate, "/workers", tc.form, tc.headers)
			if rec.Code != tc.wantStatus || rec.Header().Get("Location") != tc.wantLocation || rec.Header().Get("HX-Redirect") != tc.wantHX {
				t.Fatalf("response %d Location %q HX-Redirect %q", rec.Code, rec.Header().Get("Location"), rec.Header().Get("HX-Redirect"))
			}
			if !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("body %q does not contain %q", rec.Body.String(), tc.wantBody)
			}
			workers, err := h.store.ListWorkers()
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if len(workers) != 0 {
					t.Fatalf("created %d workers, want none", len(workers))
				}
				return
			}
			if len(workers) != 1 {
				t.Fatalf("created %d workers, want 1", len(workers))
			}
			assertWorkerFields(t, &workers[0], tc.want)
		})
	}
}

func TestHandleWebWorkerUpdate(t *testing.T) {
	existing := func() *domain.Worker {
		return &domain.Worker{
			ID: "worker-1", Name: "Old", Role: "agent", Persona: "Old persona", ReviewMode: "auto", NodeID: "node-1",
			Channels: `["slack"]`, ToolScope: `["grep"]`, Scope: `{"repos":["x/y"]}`, Triggers: "[]", Status: "active",
			ChannelConfig: `{"email":{"address":"a@example.com","imap_host":"imap","password":"old-pw","smtp_host":"smtp"},"slack":{"app_token":"old-app","bot_token":"old-bot","channel":"#old"}}`,
		}
	}
	tests := []struct {
		name string
		form url.Values
		want *domain.Worker
	}{
		{
			name: "keeps saved secrets, stored email settings and node when fields are blank or absent",
			form: url.Values{"channels": {"email"}, "slack_channel": {"#new"}, "email_address": {"b@example.com"}, "email_imap_host": {"imap2"}},
			want: &domain.Worker{
				Name: "Old", Role: "agent", Persona: "Old persona", ReviewMode: "auto", NodeID: "node-1",
				Channels: `["email"]`, ToolScope: "null", Scope: "{}", Triggers: "[]", Status: "active",
				ChannelConfig: `{"email":{"address":"a@example.com","imap_host":"imap","password_saved":true,"smtp_host":"smtp"},"slack":{"app_token_saved":true,"bot_token_saved":true,"channel":"#new"}}`,
			},
		},
		{
			name: "replaces fields, secrets and clears the node",
			form: url.Values{
				"name": {"  New  "}, "role": {" triage "}, "persona": {"New persona"}, "review_mode": {"off"}, "node_id": {""},
				"allowed_tools": {"bash"}, "allowed_repos": {"a/b"}, "max_tokens": {"5"},
				"slack_bot_token": {"new-bot"}, "slack_app_token": {"new-app"}, "email_password": {"new-pw"},
			},
			want: &domain.Worker{
				Name: "New", Role: "triage", Persona: "New persona", ReviewMode: "off", NodeID: "",
				Channels: "null", ToolScope: `["bash"]`, Scope: `{"max_tokens_per_turn":5,"repos":["a/b"]}`, Triggers: "[]", Status: "active",
				ChannelConfig: `{"email":{"address":"a@example.com","imap_host":"imap","password_saved":true,"smtp_host":"smtp"},"slack":{"app_token_saved":true,"bot_token_saved":true}}`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newWorkerPagesHub(t)
			if err := h.store.CreateWorker(existing()); err != nil {
				t.Fatal(err)
			}
			rec := postWorkerForm(t, h.handleWebWorkerUpdate, "/workers/worker-1/edit", tc.form, nil)
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/workers/worker-1" {
				t.Fatalf("response %d Location %q", rec.Code, rec.Header().Get("Location"))
			}
			got, err := h.store.GetWorker("worker-1")
			if err != nil {
				t.Fatal(err)
			}
			assertWorkerFields(t, got, tc.want)
		})
	}
	t.Run("renders not found for an unknown agent", func(t *testing.T) {
		h := newWorkerPagesHub(t)
		rec := postWorkerForm(t, h.handleWebWorkerUpdate, "/workers/missing/edit", url.Values{"name": {"x"}}, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" {
			t.Fatalf("response %d Location %q, want the not found page", rec.Code, rec.Header().Get("Location"))
		}
	})
}

func assertWorkerFields(t *testing.T, got, want *domain.Worker) {
	t.Helper()
	fields := []struct{ name, got, want string }{
		{"Name", got.Name, want.Name}, {"Role", got.Role, want.Role}, {"Persona", got.Persona, want.Persona},
		{"ReviewMode", got.ReviewMode, want.ReviewMode}, {"NodeID", got.NodeID, want.NodeID},
		{"Channels", got.Channels, want.Channels}, {"ToolScope", got.ToolScope, want.ToolScope},
		{"Scope", got.Scope, want.Scope}, {"Triggers", got.Triggers, want.Triggers}, {"Status", got.Status, want.Status},
		{"ChannelConfig", got.ChannelConfig, want.ChannelConfig},
	}
	for _, f := range fields {
		if f.got != f.want {
			t.Errorf("%s = %q, want %q", f.name, f.got, f.want)
		}
	}
}
