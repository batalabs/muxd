// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"os"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
)

func TestGetKey(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	prefs := config.Preferences{ZAICodingPlan: true}
	if err := prefs.Set("openai.api_key", "sk-openai"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		provider string
		want     string
	}{
		{name: "reads the saved key for a provider", provider: "openai", want: "sk-openai"},
		{name: "returns empty for a provider without a key", provider: "grok", want: ""},
		{name: "returns empty for Ollama", provider: "ollama", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := getKey(prefs, tc.provider); got != tc.want {
				t.Errorf("getKey(%q) = %q, want %q", tc.provider, got, tc.want)
			}
		})
	}
}

func TestSetKey(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		value    string
		wantErr  bool
	}{
		{name: "saves the key in the credential store", provider: "anthropic", value: "sk-ant"},
		{name: "leaves other keys untouched", provider: "mistral", value: "m-key"},
		{name: "returns error for an unknown provider instead of dropping the key", provider: "acme", value: "k", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			keyring.MockInit()
			t.Cleanup(keyring.MockInit)
			prefs := config.Preferences{Model: "gpt-5"}
			if err := prefs.Set("openai.api_key", "sk-openai"); err != nil {
				t.Fatal(err)
			}
			err := setKey(&prefs, tc.provider, tc.value)
			if (err != nil) != tc.wantErr {
				t.Fatalf("setKey(%q) error = %v, wantErr %v", tc.provider, err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if got, err := config.GetCredential(config.SecretService, tc.provider+".api_key"); err != nil || got != tc.value {
				t.Errorf("credential store = %q, %v; want %q", got, err, tc.value)
			}
			if getKey(prefs, "openai") != "sk-openai" || prefs.Model != "gpt-5" {
				t.Errorf("setKey(%q) changed other preferences", tc.provider)
			}
			if err := config.SavePreferences(prefs); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(config.ConfigFilePath())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), tc.value) {
				t.Errorf("config.json holds the key:\n%s", raw)
			}
		})
	}
}

func TestConfigureWorker_savesKeyOutsideConfigJSON(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	if err := config.SavePreferences(config.Preferences{}); err != nil {
		t.Fatal(err)
	}
	var err error
	withStdio(t, "openai\nsk-typed-key-wxyz\ngpt-fixture\nn\n", func() { err = configureWorker() })
	if err != nil {
		t.Fatalf("configureWorker() error = %v", err)
	}
	raw, err := os.ReadFile(config.ConfigFilePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-typed-key-wxyz") {
		t.Fatalf("config.json holds the key:\n%s", raw)
	}
	if got := config.StoredSecret(config.LoadPreferences(), "openai.api_key"); got != "sk-typed-key-wxyz" {
		t.Fatalf("saved key = %q", got)
	}
}

// withStdio feeds input to os.Stdin and discards os.Stdout for fn.
func withStdio(t *testing.T, input string, fn func()) {
	t.Helper()
	in, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	prevIn, prevOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = in, out
	t.Cleanup(func() {
		os.Stdin, os.Stdout = prevIn, prevOut
		_ = in.Close()
		_ = out.Close()
	})
	fn()
}

func TestConfigureWorker(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantErr   string
		wantModel string
		wantURL   string
	}{
		{name: "saves an Ollama worker chosen by number", input: "3\nhttp://127.0.0.1:1\nqwen-fixture\nn\n",
			wantModel: "qwen-fixture", wantURL: "http://127.0.0.1:1"},
		{name: "rejects Google", input: "google\n", wantErr: "supported worker provider"},
		{name: "rejects an unknown provider", input: "nope\n", wantErr: "supported worker provider"},
		{name: "requires a model", input: "ollama\n\n\n", wantErr: "model is required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := config.SavePreferences(config.Preferences{}); err != nil {
				t.Fatal(err)
			}
			var err error
			withStdio(t, tc.input, func() { err = configureWorker() })
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("configureWorker() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("configureWorker() error = %v", err)
			}
			prefs := config.LoadPreferences()
			if prefs.Provider != "ollama" || prefs.Model != tc.wantModel || prefs.LocalModels["ollama"] != tc.wantModel || prefs.OllamaURL != tc.wantURL {
				t.Fatalf("saved provider %q model %q local %q url %q", prefs.Provider, prefs.Model, prefs.LocalModels["ollama"], prefs.OllamaURL)
			}
		})
	}
}

func TestResolveWorkerProvider(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "maps 2 to OpenAI", input: "2", want: "openai"},
		{name: "maps 3 to Ollama", input: "3", want: "ollama"},
		{name: "accepts a provider name", input: "zai", want: "zai"},
		{name: "requires a provider", input: "", wantErr: true},
		{name: "rejects Google", input: "google", wantErr: true},
		{name: "rejects an unknown provider", input: "nope", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveWorkerProvider(tc.input)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("resolveWorkerProvider(%q) = %q, %v; want %q, wantErr %v", tc.input, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestSavedWorkerProvider(t *testing.T) {
	tests := []struct {
		name  string
		prefs config.Preferences
		want  string
	}{
		{name: "uses the saved provider", prefs: config.Preferences{Provider: "zai", Model: "openai/gpt"}, want: "zai"},
		{name: "falls back to the model prefix", prefs: config.Preferences{Model: "openai/gpt"}, want: "openai"},
		{name: "is empty without either", prefs: config.Preferences{Model: "gpt"}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := savedWorkerProvider(tc.prefs); got != tc.want {
				t.Fatalf("savedWorkerProvider() = %q, want %q", got, tc.want)
			}
		})
	}
}
