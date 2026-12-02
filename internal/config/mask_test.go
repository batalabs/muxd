// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import "testing"

func TestPreferences_Masked(t *testing.T) {
	p := Preferences{
		Model:           "claude-sonnet",
		AnthropicAPIKey: "sk-ant-secret-1234",
		DaemonAuthToken: "daemon-token-abcd",
		SlackBotToken:   "xoxb-slack-wxyz",
		OllamaURL:       "http://localhost:11434",
		FooterTokens:    true,
	}
	got := p.Masked()
	tests := []struct {
		name, got, want string
	}{
		{"masks an API key", got.AnthropicAPIKey, "****1234"},
		{"masks an auth token", got.DaemonAuthToken, "****abcd"},
		{"masks a channel token", got.SlackBotToken, "****wxyz"},
		{"leaves an unset key empty", got.OpenAIAPIKey, ""},
		{"keeps the model", got.Model, "claude-sonnet"},
		{"keeps a URL", got.OllamaURL, "http://localhost:11434"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
	if !got.FooterTokens {
		t.Error("Masked changed a non-secret boolean")
	}
	if p.AnthropicAPIKey != "sk-ant-secret-1234" {
		t.Error("Masked modified the original preferences")
	}
}
