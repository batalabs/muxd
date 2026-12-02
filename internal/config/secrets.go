// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
)

// SecretService is the credential-store service that holds the keys set with
// /config set. Each key is saved under its config key name as the user, for
// example "anthropic.api_key".
const SecretService = "muxd provider keys"

// SecretFields is the config.json shape of the keys that older versions kept
// in plain text. It is only used to read those files during migration, to
// keep a key on disk while the credential store cannot take it, and to report
// masked values from the worker's settings API.
type SecretFields struct {
	AnthropicAPIKey string `json:"anthropic_api_key,omitempty"`
	ZAIAPIKey       string `json:"zai_api_key,omitempty"`
	GrokAPIKey      string `json:"grok_api_key,omitempty"`
	MistralAPIKey   string `json:"mistral_api_key,omitempty"`
	OpenAIAPIKey    string `json:"openai_api_key,omitempty"`
	GoogleAPIKey    string `json:"google_api_key,omitempty"`
	FireworksAPIKey string `json:"fireworks_api_key,omitempty"`
	DeepInfraAPIKey string `json:"deepinfra_api_key,omitempty"`
	BraveAPIKey     string `json:"brave_api_key,omitempty"`
	TextbeltAPIKey  string `json:"textbelt_api_key,omitempty"`
	DaemonAuthToken string `json:"daemon_auth_token,omitempty"`
	SlackBotToken   string `json:"slack_bot_token,omitempty"`
	SlackAppToken   string `json:"slack_app_token,omitempty"`
}

// secretSpec describes one key that lives in the credential store.
type secretSpec struct {
	Key      string // config key, e.g. "anthropic.api_key"
	JSONName string // legacy config.json field
	EnvVar   string // environment variable that overrides the saved key
	field    func(*Preferences) *string
	legacy   func(*SecretFields) *string
}

// secretSpecs lists every secret config key. daemon.auth_token is included
// because it is the bearer credential for the worker's HTTP API, which can run
// shell commands in the project: it deserves the same protection as an API key.
// The Slack tokens let anyone post as the Hub's bot.
var secretSpecs = []secretSpec{
	{"anthropic.api_key", "anthropic_api_key", "ANTHROPIC_API_KEY",
		func(p *Preferences) *string { return &p.AnthropicAPIKey }, func(s *SecretFields) *string { return &s.AnthropicAPIKey }},
	{"zai.api_key", "zai_api_key", "ZAI_API_KEY",
		func(p *Preferences) *string { return &p.ZAIAPIKey }, func(s *SecretFields) *string { return &s.ZAIAPIKey }},
	{"grok.api_key", "grok_api_key", "XAI_API_KEY",
		func(p *Preferences) *string { return &p.GrokAPIKey }, func(s *SecretFields) *string { return &s.GrokAPIKey }},
	{"mistral.api_key", "mistral_api_key", "MISTRAL_API_KEY",
		func(p *Preferences) *string { return &p.MistralAPIKey }, func(s *SecretFields) *string { return &s.MistralAPIKey }},
	{"openai.api_key", "openai_api_key", "OPENAI_API_KEY",
		func(p *Preferences) *string { return &p.OpenAIAPIKey }, func(s *SecretFields) *string { return &s.OpenAIAPIKey }},
	{"google.api_key", "google_api_key", "GOOGLE_API_KEY",
		func(p *Preferences) *string { return &p.GoogleAPIKey }, func(s *SecretFields) *string { return &s.GoogleAPIKey }},
	{"fireworks.api_key", "fireworks_api_key", "FIREWORKS_API_KEY",
		func(p *Preferences) *string { return &p.FireworksAPIKey }, func(s *SecretFields) *string { return &s.FireworksAPIKey }},
	{"deepinfra.api_key", "deepinfra_api_key", "DEEPINFRA_API_KEY",
		func(p *Preferences) *string { return &p.DeepInfraAPIKey }, func(s *SecretFields) *string { return &s.DeepInfraAPIKey }},
	{"brave.api_key", "brave_api_key", "BRAVE_SEARCH_API_KEY",
		func(p *Preferences) *string { return &p.BraveAPIKey }, func(s *SecretFields) *string { return &s.BraveAPIKey }},
	{"textbelt.api_key", "textbelt_api_key", "",
		func(p *Preferences) *string { return &p.TextbeltAPIKey }, func(s *SecretFields) *string { return &s.TextbeltAPIKey }},
	{"daemon.auth_token", "daemon_auth_token", "",
		func(p *Preferences) *string { return &p.DaemonAuthToken }, func(s *SecretFields) *string { return &s.DaemonAuthToken }},
	// The Hub's Slack tokens. The Hub's settings page assigns the fields and
	// calls SavePreferences, which moves changed values into the store.
	{"slack.bot_token", "slack_bot_token", "",
		func(p *Preferences) *string { return &p.SlackBotToken }, func(s *SecretFields) *string { return &s.SlackBotToken }},
	{"slack.app_token", "slack_app_token", "",
		func(p *Preferences) *string { return &p.SlackAppToken }, func(s *SecretFields) *string { return &s.SlackAppToken }},
}

func secretSpecFor(key string) (secretSpec, bool) {
	for _, spec := range secretSpecs {
		if spec.Key == key {
			return spec, true
		}
	}
	return secretSpec{}, false
}

// IsSecretKey reports whether a config key is kept in the credential store.
func IsSecretKey(key string) bool {
	_, ok := secretSpecFor(key)
	return ok
}

// SecretKeys returns every config key kept in the credential store.
func SecretKeys() []string {
	keys := make([]string, len(secretSpecs))
	for i, spec := range secretSpecs {
		keys[i] = spec.Key
	}
	return keys
}

// StoredSecret returns the saved value of a secret config key, ignoring
// environment variables.
func StoredSecret(p Preferences, key string) string {
	spec, ok := secretSpecFor(key)
	if !ok {
		return ""
	}
	return strings.TrimSpace(*spec.field(&p))
}

// SecretValue resolves a secret config key: its environment variable first,
// then the saved value.
func SecretValue(p Preferences, key string) string {
	spec, ok := secretSpecFor(key)
	if !ok {
		return ""
	}
	if spec.EnvVar != "" {
		if v := strings.TrimSpace(os.Getenv(spec.EnvVar)); v != "" {
			return v
		}
	}
	return StoredSecret(p, key)
}

// ProviderKey returns the provider-wide API key for a provider: its
// environment variable, else the key saved with /config set. Saved-model keys
// from the Models page are resolved by LoadProviderAPIKey.
func ProviderKey(p Preferences, providerName string) string {
	return SecretValue(p, providerName+".api_key")
}

// CopySecret copies one secret from src into p in memory only, without
// writing the credential store.
func (p *Preferences) CopySecret(src Preferences, key string) {
	spec, ok := secretSpecFor(key)
	if !ok {
		return
	}
	value := *spec.field(&src)
	*spec.field(p) = value
	if saved, ok := src.stored[key]; ok && saved == value {
		p.stored = withStored(p.stored, key, value)
	}
}

// secretDisplay masks a secret and names where it comes from.
func secretDisplay(p Preferences, spec secretSpec) string {
	if spec.EnvVar != "" {
		if v := strings.TrimSpace(os.Getenv(spec.EnvVar)); v != "" {
			return MaskKey(v) + " (from env)"
		}
	}
	if v := StoredSecret(p, spec.Key); v != "" {
		return MaskKey(v) + " (saved)"
	}
	return ""
}

// setSecret saves or, for an empty value, removes a key in the credential
// store, then updates p. On failure p keeps its previous value.
func (p *Preferences) setSecret(spec secretSpec, value string) error {
	if value == "" {
		if err := DeleteCredential(SecretService, spec.Key); err != nil {
			return fmt.Errorf("removing %s from the credential store: %w", spec.Key, err)
		}
	} else if err := SetCredential(SecretService, spec.Key, value, nil); err != nil {
		return fmt.Errorf("saving %s in the credential store: %w", spec.Key, err)
	}
	*spec.field(p) = value
	p.stored = withStored(p.stored, spec.Key, value)
	return nil
}

// withStored returns a copy of m with key set, so Preferences values copied
// earlier keep their own view of the store.
func withStored(m map[string]string, key, value string) map[string]string {
	out := make(map[string]string, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	out[key] = value
	return out
}

// loadSecrets fills p's secrets from the credential store and moves any key
// still in config.json into it. A key from config.json replaces the stored
// one, since muxd no longer writes keys there and only a person editing the
// file puts one back. It reports whether a key moved, so the caller rewrites
// config.json without it. A key the store refuses stays in memory and, on the
// next save, in config.json.
func loadSecrets(p *Preferences, legacy SecretFields) bool {
	stored := map[string]string{}
	moved, warned := false, false
	for _, spec := range secretSpecs {
		old := SanitizeValue(*spec.legacy(&legacy))
		cur, err := GetCredential(SecretService, spec.Key)
		if err != nil && !errors.Is(err, keyring.ErrNotFound) && !warned {
			fmt.Fprintf(os.Stderr, "config: reading keys from the credential store: %v\n", err)
			warned = true
		}
		if old == "" {
			if err == nil {
				stored[spec.Key] = cur
				*spec.field(p) = cur
			}
			continue
		}
		*spec.field(p) = old
		if err != nil || cur != old {
			if setErr := SetCredential(SecretService, spec.Key, old, nil); setErr != nil {
				fmt.Fprintf(os.Stderr, "config: could not move %s to the credential store, keeping it in config.json: %v\n", spec.Key, setErr)
				continue
			}
		}
		stored[spec.Key] = old
		moved = true
	}
	p.stored = stored
	return moved
}

// persistSecrets saves secrets that changed in memory since they were loaded,
// such as a key assigned directly or one the store refused at load. It
// returns the keys the store still refuses, which stay in config.json so no
// key is lost. Secrets that match what was loaded are left alone, so a stale
// copy of the preferences cannot overwrite a newer key.
func persistSecrets(p Preferences) SecretFields {
	var keep SecretFields
	for _, spec := range secretSpecs {
		value := strings.TrimSpace(*spec.field(&p))
		if value == "" {
			continue
		}
		if saved, ok := p.stored[spec.Key]; ok && saved == value {
			continue
		}
		if err := SetCredential(SecretService, spec.Key, value, nil); err != nil {
			fmt.Fprintf(os.Stderr, "config: could not save %s in the credential store, keeping it in config.json: %v\n", spec.Key, err)
			*spec.legacy(&keep) = value
		}
	}
	return keep
}

// MaskedSecrets returns every saved secret masked to its last four
// characters, in the legacy config.json field names. Empty keys stay empty.
func (p Preferences) MaskedSecrets() SecretFields {
	var out SecretFields
	for _, spec := range secretSpecs {
		*spec.legacy(&out) = MaskKey(StoredSecret(p, spec.Key))
	}
	return out
}

// mergeSecretFields copies non-empty values from src into dst.
func mergeSecretFields(dst *SecretFields, src SecretFields) {
	for _, spec := range secretSpecs {
		if v := *spec.legacy(&src); v != "" {
			*spec.legacy(dst) = v
		}
	}
}
