// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

// useSecretTestDir points the config dir at a fresh temp dir and gives the
// test an empty in-memory keyring.
func useSecretTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig := configDirOverride
	configDirOverride = dir
	keyring.MockInit()
	t.Cleanup(func() {
		configDirOverride = orig
		keyring.MockInit()
	})
	for _, spec := range secretSpecs {
		if spec.EnvVar != "" {
			t.Setenv(spec.EnvVar, "")
		}
	}
	return dir
}

// breakCredentialStore makes both the keyring and the fallback file fail.
func breakCredentialStore(t *testing.T, dir string) {
	t.Helper()
	keyring.MockInitWithError(errors.New("keyring offline"))
	if err := os.Mkdir(filepath.Join(dir, CredentialFileName), 0o700); err != nil {
		t.Fatal(err)
	}
}

func repairCredentialStore(t *testing.T, dir string) {
	t.Helper()
	keyring.MockInit()
	if err := os.Remove(filepath.Join(dir, CredentialFileName)); err != nil {
		t.Fatal(err)
	}
}

func readConfigFile(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeConfigFile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func storedSecret(t *testing.T, key string) string {
	t.Helper()
	value, err := GetCredential(SecretService, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatalf("reading %s from the credential store: %v", key, err)
	}
	return value
}

// assertNoSecretInConfig fails when config.json holds any secret field name
// or any of the given values.
func assertNoSecretInConfig(t *testing.T, dir string, values ...string) {
	t.Helper()
	raw := readConfigFile(t, dir)
	for _, spec := range secretSpecs {
		if strings.Contains(raw, `"`+spec.JSONName+`"`) {
			t.Errorf("config.json still has %s:\n%s", spec.JSONName, raw)
		}
	}
	for _, v := range values {
		if v != "" && strings.Contains(raw, v) {
			t.Errorf("config.json contains key material %q:\n%s", v, raw)
		}
	}
}

const legacyConfig = `{
  "model": "claude-sonnet",
  "anthropic_api_key": "sk-ant-legacy-1111",
  "brave_api_key": "brave-legacy-2222",
  "textbelt_api_key": "textbelt-legacy-3333",
  "daemon_auth_token": "daemon-legacy-4444",
  "slack_bot_token": "xoxb-legacy-5555",
  "slack_app_token": "xapp-legacy-6666"
}`

func TestLoadPreferences_migratesKeysToCredentialStore(t *testing.T) {
	tests := []struct {
		key, value string
	}{
		{"anthropic.api_key", "sk-ant-legacy-1111"},
		{"brave.api_key", "brave-legacy-2222"},
		{"textbelt.api_key", "textbelt-legacy-3333"},
		{"daemon.auth_token", "daemon-legacy-4444"},
		{"slack.bot_token", "xoxb-legacy-5555"},
		{"slack.app_token", "xapp-legacy-6666"},
	}
	dir := useSecretTestDir(t)
	writeConfigFile(t, dir, legacyConfig)

	p := LoadPreferences()

	for _, tc := range tests {
		t.Run("moves "+tc.key, func(t *testing.T) {
			if got := storedSecret(t, tc.key); got != tc.value {
				t.Errorf("credential store %s = %q, want %q", tc.key, got, tc.value)
			}
			if got := StoredSecret(p, tc.key); got != tc.value {
				t.Errorf("StoredSecret(%s) = %q, want %q", tc.key, got, tc.value)
			}
		})
	}
	t.Run("removes keys from config.json and keeps other settings", func(t *testing.T) {
		assertNoSecretInConfig(t, dir, "legacy-1111", "legacy-2222", "legacy-3333", "legacy-4444", "legacy-5555", "legacy-6666")
		if !strings.Contains(readConfigFile(t, dir), `"claude-sonnet"`) {
			t.Errorf("config.json lost the model:\n%s", readConfigFile(t, dir))
		}
	})
	t.Run("is idempotent", func(t *testing.T) {
		before := readConfigFile(t, dir)
		again := LoadPreferences()
		if got := ProviderKey(again, "anthropic"); got != "sk-ant-legacy-1111" {
			t.Errorf("ProviderKey after second load = %q", got)
		}
		if after := readConfigFile(t, dir); after != before {
			t.Errorf("second load rewrote config.json:\n%s\n---\n%s", before, after)
		}
	})
}

func TestLoadPreferences_keepsKeyWhenCredentialStoreFails(t *testing.T) {
	dir := useSecretTestDir(t)
	writeConfigFile(t, dir, legacyConfig)
	breakCredentialStore(t, dir)

	p := LoadPreferences()
	if got := ProviderKey(p, "anthropic"); got != "sk-ant-legacy-1111" {
		t.Fatalf("ProviderKey with a failing store = %q, want the legacy key", got)
	}
	// Saving an unrelated change must keep the unmigrated key on disk.
	if err := p.Set("model", "claude-opus"); err != nil {
		t.Fatal(err)
	}
	if err := SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	if raw := readConfigFile(t, dir); !strings.Contains(raw, "sk-ant-legacy-1111") || !strings.Contains(raw, "claude-opus") {
		t.Fatalf("config.json lost the unmigrated key or the change:\n%s", raw)
	}

	repairCredentialStore(t, dir)
	p = LoadPreferences()
	if got := storedSecret(t, "anthropic.api_key"); got != "sk-ant-legacy-1111" {
		t.Errorf("credential store after repair = %q", got)
	}
	if got := ProviderKey(p, "anthropic"); got != "sk-ant-legacy-1111" {
		t.Errorf("ProviderKey after repair = %q", got)
	}
	assertNoSecretInConfig(t, dir, "sk-ant-legacy-1111")
}

func TestLoadPreferences_handEditedKeyReplacesStoredKey(t *testing.T) {
	dir := useSecretTestDir(t)
	if err := SetCredential(SecretService, "openai.api_key", "sk-old-0000", nil); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, dir, `{"openai_api_key": "sk-new-9999"}`)

	p := LoadPreferences()
	if got := ProviderKey(p, "openai"); got != "sk-new-9999" {
		t.Errorf("ProviderKey = %q, want the key from config.json", got)
	}
	if got := storedSecret(t, "openai.api_key"); got != "sk-new-9999" {
		t.Errorf("credential store = %q, want sk-new-9999", got)
	}
	assertNoSecretInConfig(t, dir, "sk-new-9999")
}

func TestLoadPreferences_migratesLegacyPreferencesFile(t *testing.T) {
	dir := useSecretTestDir(t)
	writeConfigFile(t, dir, `{"model":"old"}`)
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"model":"new","grok_api_key":"xai-legacy-5555"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := LoadPreferences()
	if got := ProviderKey(p, "grok"); got != "xai-legacy-5555" {
		t.Errorf("ProviderKey(grok) = %q", got)
	}
	if got := storedSecret(t, "grok.api_key"); got != "xai-legacy-5555" {
		t.Errorf("credential store grok = %q", got)
	}
	assertNoSecretInConfig(t, dir, "xai-legacy-5555")
}

func TestPreferences_SetSecretWritesCredentialStore(t *testing.T) {
	for _, spec := range secretSpecs {
		t.Run(spec.Key, func(t *testing.T) {
			dir := useSecretTestDir(t)
			value := "secret-value-for-" + strings.ReplaceAll(spec.Key, ".", "-")
			p := DefaultPreferences()
			if err := p.Set(spec.Key, value); err != nil {
				t.Fatal(err)
			}
			if err := SavePreferences(p); err != nil {
				t.Fatal(err)
			}
			if got := storedSecret(t, spec.Key); got != value {
				t.Errorf("credential store = %q, want %q", got, value)
			}
			assertNoSecretInConfig(t, dir, value)
			if got := StoredSecret(LoadPreferences(), spec.Key); got != value {
				t.Errorf("reloaded StoredSecret = %q, want %q", got, value)
			}

			if err := p.Set(spec.Key, ""); err != nil {
				t.Fatal(err)
			}
			if got := storedSecret(t, spec.Key); got != "" {
				t.Errorf("credential store after unset = %q, want empty", got)
			}
			if got := StoredSecret(LoadPreferences(), spec.Key); got != "" {
				t.Errorf("reloaded StoredSecret after unset = %q", got)
			}
		})
	}
}

func TestPreferences_SetSecretFailureLeavesValueUnchanged(t *testing.T) {
	dir := useSecretTestDir(t)
	p := DefaultPreferences()
	if err := p.Set("openai.api_key", "sk-first-1234"); err != nil {
		t.Fatal(err)
	}
	breakCredentialStore(t, dir)
	if err := p.Set("openai.api_key", "sk-second-5678"); err == nil {
		t.Fatal("Set succeeded although the credential store failed")
	}
	if got := StoredSecret(p, "openai.api_key"); got != "sk-first-1234" {
		t.Errorf("in-memory key = %q, want the previous key", got)
	}
	if err := SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	assertNoSecretInConfig(t, dir, "sk-second-5678", "sk-first-1234")
}

func TestSavePreferences_persistsAssignedKeyToCredentialStore(t *testing.T) {
	dir := useSecretTestDir(t)
	p := DefaultPreferences()
	p.ZAIAPIKey = "zai-assigned-7777"
	if err := SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	if got := storedSecret(t, "zai.api_key"); got != "zai-assigned-7777" {
		t.Errorf("credential store = %q", got)
	}
	assertNoSecretInConfig(t, dir, "zai-assigned-7777")
}

func TestSavePreferences_staleCopyDoesNotOverwriteNewerKey(t *testing.T) {
	dir := useSecretTestDir(t)
	writeConfigFile(t, dir, `{"anthropic_api_key":"sk-ant-first-1111"}`)
	stale := LoadPreferences()

	fresh := LoadPreferences()
	if err := fresh.Set("anthropic.api_key", "sk-ant-second-2222"); err != nil {
		t.Fatal(err)
	}
	if err := stale.Set("model", "claude-haiku"); err != nil {
		t.Fatal(err)
	}
	if err := SavePreferences(stale); err != nil {
		t.Fatal(err)
	}
	if got := storedSecret(t, "anthropic.api_key"); got != "sk-ant-second-2222" {
		t.Errorf("credential store = %q, want the newer key", got)
	}
}

func TestProviderKey_envTakesPrecedence(t *testing.T) {
	tests := []struct {
		name, env, stored, want string
	}{
		{"env wins over stored", "env-key-1111", "stored-key-2222", "env-key-1111"},
		{"stored used without env", "", "stored-key-2222", "stored-key-2222"},
		{"empty when neither", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useSecretTestDir(t)
			t.Setenv("OPENAI_API_KEY", tc.env)
			p := DefaultPreferences()
			if tc.stored != "" {
				if err := p.Set("openai.api_key", tc.stored); err != nil {
					t.Fatal(err)
				}
			}
			p = LoadPreferences()
			if got := ProviderKey(p, "openai"); got != tc.want {
				t.Errorf("ProviderKey = %q, want %q", got, tc.want)
			}
			key, _ := LoadProviderAPIKey(p, "openai")
			if key != tc.want {
				t.Errorf("LoadProviderAPIKey = %q, want %q", key, tc.want)
			}
		})
	}
}

func TestPreferences_secretDisplayShowsSource(t *testing.T) {
	tests := []struct {
		name, env, stored, want string
	}{
		{"env", "env-key-1111", "stored-key-2222", "****1111 (from env)"},
		{"saved", "", "stored-key-2222", "****2222 (saved)"},
		{"none", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useSecretTestDir(t)
			t.Setenv("ANTHROPIC_API_KEY", tc.env)
			p := DefaultPreferences()
			if tc.stored != "" {
				if err := p.Set("anthropic.api_key", tc.stored); err != nil {
					t.Fatal(err)
				}
			}
			if got := p.Get("anthropic.api_key"); got != tc.want {
				t.Errorf("Get = %q, want %q", got, tc.want)
			}
			if got := p.entryMap()["anthropic.api_key"]; got != tc.want {
				t.Errorf("All entry = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExecuteConfigAction_masksEverySecretKey(t *testing.T) {
	for _, spec := range secretSpecs {
		t.Run(spec.Key, func(t *testing.T) {
			dir := useSecretTestDir(t)
			value := "raw-secret-" + strings.ReplaceAll(spec.Key, ".", "-") + "-9876"
			p := DefaultPreferences()
			setOut, err := ExecuteConfigAction(&p, []string{"set", spec.Key, value})
			if err != nil {
				t.Fatal(err)
			}
			showOut, err := ExecuteConfigAction(&p, []string{"show"})
			if err != nil {
				t.Fatal(err)
			}
			listed := false
			for _, k := range ValidConfigKeys() {
				listed = listed || k == spec.Key
			}
			for name, out := range map[string]string{"set": setOut, "show": showOut} {
				if strings.Contains(out, value) || strings.Contains(out, "secret-") {
					t.Errorf("/config %s output leaks the key:\n%s", name, out)
				}
				if (name == "set" || listed) && !strings.Contains(out, "****9876") {
					t.Errorf("/config %s output does not show the masked key:\n%s", name, out)
				}
			}
			assertNoSecretInConfig(t, dir, value)

			unsetOut, err := ExecuteConfigAction(&p, []string{"unset", spec.Key})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(unsetOut, value) {
				t.Errorf("/config unset output leaks the key: %s", unsetOut)
			}
			if got := storedSecret(t, spec.Key); got != "" {
				t.Errorf("credential store after unset = %q", got)
			}
		})
	}
}

func TestExecuteConfigAction_resetKeepsKeys(t *testing.T) {
	useSecretTestDir(t)
	p := DefaultPreferences()
	if err := p.Set("mistral.api_key", "mistral-key-4321"); err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteConfigAction(&p, []string{"reset"}); err != nil {
		t.Fatal(err)
	}
	if got := ProviderKey(LoadPreferences(), "mistral"); got != "mistral-key-4321" {
		t.Errorf("key after reset = %q, want it kept", got)
	}
}

func TestPreferences_MaskedSecrets(t *testing.T) {
	p := Preferences{AnthropicAPIKey: "sk-ant-secret-1234", DaemonAuthToken: "token-abcd", SlackBotToken: "xoxb-wxyz"}
	got := p.MaskedSecrets()
	if got.AnthropicAPIKey != "****1234" || got.DaemonAuthToken != "****abcd" || got.SlackBotToken != "****wxyz" || got.OpenAIAPIKey != "" {
		t.Errorf("MaskedSecrets = %+v", got)
	}
	masked := p.Masked()
	if masked.AnthropicAPIKey != "****1234" || masked.DaemonAuthToken != "****abcd" {
		t.Errorf("Masked left secrets visible: %q %q", masked.AnthropicAPIKey, masked.DaemonAuthToken)
	}
}

func TestSavePreferences_slackTokensAssignedByHubGoToCredentialStore(t *testing.T) {
	dir := useSecretTestDir(t)
	p := LoadPreferences()
	p.SlackBotToken, p.SlackAppToken = "xoxb-hub-1234", "xapp-hub-5678"
	if err := SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	assertNoSecretInConfig(t, dir, "xoxb-hub-1234", "xapp-hub-5678")
	again := LoadPreferences()
	if again.SlackBotToken != "xoxb-hub-1234" || again.SlackAppToken != "xapp-hub-5678" {
		t.Errorf("reloaded Slack tokens %q %q", again.SlackBotToken, again.SlackAppToken)
	}
}
