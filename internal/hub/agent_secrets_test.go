// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/domain"
)

// fakeAgentSecrets is an in-memory agentSecretStore. failSet makes Set fail
// for the named users; dropSet makes Set report success without keeping the
// value; getErr makes every Get fail.
type fakeAgentSecrets struct {
	mu      sync.Mutex
	values  map[string]string
	failSet map[string]bool
	dropSet bool
	getErr  error
}

func newFakeAgentSecrets() *fakeAgentSecrets {
	return &fakeAgentSecrets{values: map[string]string{}, failSet: map[string]bool{}}
}

func (f *fakeAgentSecrets) Get(user string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.values[user]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return v, nil
}

func (f *fakeAgentSecrets) Set(user, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSet[user] {
		return errors.New("credential store unavailable")
	}
	if !f.dropSet {
		f.values[user] = value
	}
	return nil
}

func (f *fakeAgentSecrets) Delete(user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.values[user]; !ok {
		return keyring.ErrNotFound
	}
	delete(f.values, user)
	return nil
}

func (f *fakeAgentSecrets) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.values)
}

func TestPublicChannelConfig(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantConfig string
		wantStatus map[string]string
	}{
		{
			name:       "drops plaintext secrets and reports them saved",
			raw:        `{"email":{"address":"a@example.com","password":"pw"},"slack":{"app_token":"","bot_token":"xoxb-1","channel":"#dev"}}`,
			wantConfig: `{"email":{"address":"a@example.com"},"slack":{"channel":"#dev"}}`,
			wantStatus: map[string]string{"slack.bot_token": "saved", "slack.app_token": "not set", "email.password": "saved"},
		},
		{
			name:       "drops saved markers",
			raw:        `{"slack":{"bot_token_saved":true,"channel":"#dev"}}`,
			wantConfig: `{"slack":{"channel":"#dev"}}`,
			wantStatus: map[string]string{"slack.bot_token": "saved", "slack.app_token": "not set", "email.password": "not set"},
		},
		{
			name:       "keeps settings it does not know",
			raw:        `{"sms":{"phone_numbers":["+1555"]},"webhook":{"enabled":true}}`,
			wantConfig: `{"sms":{"phone_numbers":["+1555"]},"webhook":{"enabled":true}}`,
			wantStatus: map[string]string{"slack.bot_token": "not set", "slack.app_token": "not set", "email.password": "not set"},
		},
		{
			name:       "returns an empty config for invalid JSON",
			raw:        `{"slack":`,
			wantConfig: `{}`,
			wantStatus: map[string]string{"slack.bot_token": "not set", "slack.app_token": "not set", "email.password": "not set"},
		},
		{
			name:       "treats null and empty as no config",
			raw:        `null`,
			wantConfig: `{}`,
			wantStatus: map[string]string{"slack.bot_token": "not set", "slack.app_token": "not set", "email.password": "not set"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := publicChannelConfig(tc.raw); got != tc.wantConfig {
				t.Errorf("publicChannelConfig = %s, want %s", got, tc.wantConfig)
			}
			status := agentSecretStatus(&domain.Worker{ChannelConfig: tc.raw})
			for field, want := range tc.wantStatus {
				if status[field] != want {
					t.Errorf("status[%s] = %q, want %q", field, status[field], want)
				}
			}
		})
	}
}

func TestSaveAgentChannelConfig(t *testing.T) {
	tests := []struct {
		name      string
		submitted string
		previous  string
		want      string
		wantSaved map[agentSecretField]string
	}{
		{
			name:      "moves submitted secrets out of the config",
			submitted: `{"slack":{"bot_token":"new-bot","app_token":"new-app","channel":"#dev"}}`,
			want:      `{"slack":{"app_token_saved":true,"bot_token_saved":true,"channel":"#dev"}}`,
			wantSaved: map[agentSecretField]string{slackBotToken: "new-bot", slackAppToken: "new-app"},
		},
		{
			name:      "keeps saved secrets that are left blank",
			submitted: `{"slack":{"bot_token":"","channel":"#new"}}`,
			previous:  `{"slack":{"bot_token_saved":true,"app_token_saved":true,"channel":"#old"}}`,
			want:      `{"slack":{"app_token_saved":true,"bot_token_saved":true,"channel":"#new"}}`,
		},
		{
			name:      "moves a secret a failed migration left in the row",
			submitted: `{"email":{"address":"a@example.com"}}`,
			previous:  `{"email":{"address":"a@example.com","password":"old-pw"}}`,
			want:      `{"email":{"address":"a@example.com","password_saved":true}}`,
			wantSaved: map[agentSecretField]string{emailPassword: "old-pw"},
		},
		{
			name:      "ignores saved markers a client sends",
			submitted: `{"slack":{"bot_token_saved":true}}`,
			want:      `{}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			secrets := newFakeAgentSecrets()
			h := &Hub{agentSecrets: secrets}
			got, err := h.saveAgentChannelConfig("agent-1", tc.submitted, tc.previous)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("config = %s, want %s", got, tc.want)
			}
			for f, want := range tc.wantSaved {
				if v, _ := secrets.Get(agentSecretUser("agent-1", f)); v != want {
					t.Errorf("stored %s = %q, want %q", f.name(), v, want)
				}
			}
		})
	}
	t.Run("fails without changing the config when a secret cannot be saved", func(t *testing.T) {
		secrets := newFakeAgentSecrets()
		secrets.failSet[agentSecretUser("agent-1", slackBotToken)] = true
		h := &Hub{agentSecrets: secrets}
		if _, err := h.saveAgentChannelConfig("agent-1", `{"slack":{"bot_token":"x"}}`, ""); err == nil {
			t.Fatal("saved a config whose secret was not stored")
		}
	})
	t.Run("rejects invalid JSON", func(t *testing.T) {
		h := &Hub{agentSecrets: newFakeAgentSecrets()}
		if _, err := h.saveAgentChannelConfig("agent-1", `{`, ""); err == nil {
			t.Fatal("accepted invalid channel config")
		}
	})
}

func TestAgentSecret(t *testing.T) {
	secrets := newFakeAgentSecrets()
	h := &Hub{agentSecrets: secrets}
	if err := secrets.Set(agentSecretUser("a1", slackBotToken), "stored-bot"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		config string
		want   string
	}{
		{name: "reads a saved secret from the credential store", config: `{"slack":{"bot_token_saved":true}}`, want: "stored-bot"},
		{name: "reads a secret not yet moved from the row", config: `{"slack":{"bot_token":"row-bot"}}`, want: "row-bot"},
		{name: "returns nothing without a marker", config: `{}`, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := h.agentSecret(&domain.Worker{ID: "a1", ChannelConfig: tc.config}, slackBotToken)
			if err != nil || got != tc.want {
				t.Fatalf("agentSecret = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	t.Run("returns nothing when the marked secret is missing", func(t *testing.T) {
		got, err := h.agentSecret(&domain.Worker{ID: "a1", ChannelConfig: `{"slack":{"app_token_saved":true}}`}, slackAppToken)
		if err != nil || got != "" {
			t.Fatalf("agentSecret = %q, %v", got, err)
		}
	})
}

func TestCredentialAgentSecrets(t *testing.T) {
	user := agentSecretUser(domain.NewUUID(), slackBotToken)
	store := credentialAgentSecrets{}
	if err := store.Set(user, "round-trip"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(user); err != nil || got != "round-trip" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	if err := store.Delete(user); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(user); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("Get after Delete: %v", err)
	}
}
