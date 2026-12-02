// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func formRequest(values url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func TestSplitFormList(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "returns nil for an empty value", input: "", want: nil},
		{name: "trims entries and drops blanks", input: " a, ,b ,", want: []string{"a", "b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := splitFormList(tc.input); !slices.Equal(got, tc.want) {
				t.Fatalf("splitFormList(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestWorkerScopeJSON(t *testing.T) {
	tests := []struct {
		name string
		form url.Values
		want string
	}{
		{name: "is empty without limits", form: url.Values{}, want: "{}"},
		{name: "ignores non-positive and invalid limits", form: url.Values{"max_tokens": {"-1"}, "max_cost": {"x"}, "max_iters": {"0"}}, want: "{}"},
		{name: "includes every limit", form: url.Values{"allowed_repos": {"a/b"}, "max_tokens": {"10"}, "max_cost": {"2"}, "max_iters": {"4"}},
			want: `{"max_cost_per_day":2,"max_iterations":4,"max_tokens_per_turn":10,"repos":["a/b"]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := workerScopeJSON(formRequest(tc.form)); got != tc.want {
				t.Fatalf("workerScopeJSON() = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestWorkerFormChannelConfig(t *testing.T) {
	tests := []struct {
		name     string
		form     url.Values
		previous string
		want     string
	}{
		{
			name: "builds the Slack settings from the form",
			form: url.Values{"slack_channel": {" #dev "}, "slack_bot_token": {"bot"}, "slack_app_token": {"app"}},
			want: `{"slack":{"app_token":"app","bot_token":"bot","channel":"#dev"}}`,
		},
		{
			name:     "leaves blank tokens out and keeps other channels",
			form:     url.Values{"slack_channel": {"#new"}, "email_password": {"ignored"}},
			previous: `{"email":{"address":"a@example.com","password_saved":true},"slack":{"bot_token_saved":true,"channel":"#old"}}`,
			want:     `{"email":{"address":"a@example.com","password_saved":true},"slack":{"channel":"#new"}}`,
		},
		{
			name: "drops an emptied Slack section",
			form: url.Values{}, previous: `{"slack":{"channel":"#old"}}`,
			want: `{}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := workerFormChannelConfig(formRequest(tc.form), tc.previous); got != tc.want {
				t.Fatalf("config = %s, want %s", got, tc.want)
			}
		})
	}
}
