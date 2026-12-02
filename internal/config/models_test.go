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

// useTempConfigDir points ConfigDir at a fresh directory for one test.
func useTempConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig := configDirOverride
	configDirOverride = dir
	t.Cleanup(func() { configDirOverride = orig })
	for _, env := range []string{"ZAI_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(env, "")
	}
	return dir
}

func TestLoadSavedModels_migratesSingleModel(t *testing.T) {
	tests := []struct {
		name  string
		prefs Preferences
		want  []SavedModel
	}{
		{"no model configured", Preferences{}, []SavedModel{}},
		{"zai coding plan", Preferences{Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true},
			[]SavedModel{{ID: migratedModelID, Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true}}},
		{"ollama keeps its URL", Preferences{Provider: "ollama", Model: "qwen", OllamaURL: "http://box:11434"},
			[]SavedModel{{ID: migratedModelID, Provider: "ollama", Model: "qwen", OllamaURL: "http://box:11434"}}},
		{"coding plan flag ignored for other providers", Preferences{Provider: "openai", Model: "gpt-5", ZAICodingPlan: true},
			[]SavedModel{{ID: migratedModelID, Provider: "openai", Model: "gpt-5"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTempConfigDir(t)
			got, err := LoadSavedModels(tt.prefs)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) || (len(got) == 1 && got[0] != tt.want[0]) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			if len(got) == 1 && !got[0].Active(tt.prefs) {
				t.Fatal("migrated entry is not the active model")
			}
		})
	}
}

func TestSaveSavedModels_roundTripWithoutKeys(t *testing.T) {
	dir := useTempConfigDir(t)
	prefs := Preferences{Provider: "zai", Model: "glm-5.3"}
	models := []SavedModel{{ID: "a", Provider: "zai", Model: "glm-5.3", KeySaved: true}}
	if err := SaveSavedModels(models); err != nil {
		t.Fatal(err)
	}
	if err := SetSavedModelKey("a", "secret-zai-key"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteSavedModelKey("a") })
	raw, err := os.ReadFile(filepath.Join(dir, savedModelsFileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret-zai-key") {
		t.Fatal("models.json contains the API key")
	}
	got, err := LoadSavedModels(prefs)
	if err != nil || len(got) != 1 || got[0] != models[0] {
		t.Fatalf("got %+v, %v", got, err)
	}
	// An emptied list stays empty instead of migrating again.
	if err := SaveSavedModels(nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadSavedModels(prefs); len(got) != 0 {
		t.Fatalf("emptied list came back as %+v", got)
	}
}

func TestLoadProviderAPIKey_savedModels(t *testing.T) {
	tests := []struct {
		name   string
		prefs  Preferences
		env    string
		models []SavedModel
		keys   map[string]string
		want   string
	}{
		{"active entry's key wins over the provider-wide key",
			Preferences{Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true, ZAIAPIKey: "wide"}, "",
			[]SavedModel{{ID: "plan", Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true, KeySaved: true}},
			map[string]string{"plan": "plan-key"}, "plan-key"},
		{"environment wins over saved keys",
			Preferences{Provider: "zai", Model: "glm-5.3"}, "env-key",
			[]SavedModel{{ID: "a", Provider: "zai", Model: "glm-5.3", KeySaved: true}},
			map[string]string{"a": "saved"}, "env-key"},
		{"provider-wide key wins over an inactive entry",
			Preferences{Provider: "openai", Model: "gpt-5", ZAIAPIKey: "wide"}, "",
			[]SavedModel{{ID: "a", Provider: "zai", Model: "glm-5.3", KeySaved: true}},
			map[string]string{"a": "saved"}, "wide"},
		{"inactive entry's key is the last fallback",
			Preferences{Provider: "openai", Model: "gpt-5"}, "",
			[]SavedModel{{ID: "a", Provider: "zai", Model: "glm-5.3", KeySaved: true}},
			map[string]string{"a": "saved"}, "saved"},
		{"entries without a saved key are skipped",
			Preferences{Provider: "zai", Model: "glm-5.3"}, "",
			[]SavedModel{{ID: "a", Provider: "zai", Model: "glm-5.3"}},
			map[string]string{"a": "stale"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTempConfigDir(t)
			t.Setenv("ZAI_API_KEY", tt.env)
			if err := SaveSavedModels(tt.models); err != nil {
				t.Fatal(err)
			}
			for id, key := range tt.keys {
				if err := SetSavedModelKey(id, key); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = DeleteSavedModelKey(id) })
			}
			got, err := LoadProviderAPIKey(tt.prefs, "zai")
			if tt.want == "" {
				if err == nil {
					t.Fatalf("got key %q, want an error", got)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestSavedModelAPIKey(t *testing.T) {
	useTempConfigDir(t)
	if err := SetSavedModelKey("k", "entry-key"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = DeleteSavedModelKey("k") })
	tests := []struct {
		name    string
		prefs   Preferences
		model   SavedModel
		want    string
		wantErr bool
	}{
		{"ollama needs no key", Preferences{}, SavedModel{Provider: "ollama"}, "", false},
		{"entry key", Preferences{OpenAIAPIKey: "wide"}, SavedModel{ID: "k", Provider: "openai", KeySaved: true}, "entry-key", false},
		{"falls back to the provider-wide key", Preferences{OpenAIAPIKey: "wide"}, SavedModel{ID: "none", Provider: "openai", KeySaved: true}, "wide", false},
		{"errors without any key", Preferences{}, SavedModel{ID: "none", Provider: "openai"}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SavedModelAPIKey(tt.prefs, tt.model)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("got %q, %v; want %q (error %v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestActivateSavedModel(t *testing.T) {
	tests := []struct {
		name  string
		start Preferences
		model SavedModel
		check func(Preferences) bool
	}{
		{"zai coding plan sets the endpoint flag", Preferences{},
			SavedModel{Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true},
			func(p Preferences) bool { return p.ZAICodingPlan && p.LocalModels["zai"] == "glm-5.3" }},
		{"zai pay as you go clears the flag", Preferences{ZAICodingPlan: true},
			SavedModel{Provider: "zai", Model: "glm-5.3"},
			func(p Preferences) bool { return !p.ZAICodingPlan }},
		{"ollama URL applied", Preferences{},
			SavedModel{Provider: "ollama", Model: "q", OllamaURL: "http://h:1"},
			func(p Preferences) bool { return p.OllamaURL == "http://h:1" }},
		{"other providers keep the coding plan flag", Preferences{ZAICodingPlan: true},
			SavedModel{Provider: "openai", Model: "gpt-5"},
			func(p Preferences) bool { return p.ZAICodingPlan }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.start
			ActivateSavedModel(&p, tt.model)
			if p.Provider != tt.model.Provider || p.Model != tt.model.Model || !tt.check(p) || !tt.model.Active(p) {
				t.Fatalf("unexpected prefs %+v", p)
			}
		})
	}
}

func TestSavedModelKey_credentialFileFallback(t *testing.T) {
	dir := useTempConfigDir(t)
	keyring.MockInitWithError(errors.New("no secret service"))
	t.Cleanup(keyring.MockInit)
	if err := SetSavedModelKey("f", "file-key"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, CredentialFileName)); err != nil {
		t.Fatalf("fallback file not written: %v", err)
	}
	if err := SaveSavedModels([]SavedModel{{ID: "f", Provider: "zai", Model: "glm", KeySaved: true}}); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadProviderAPIKey(Preferences{Provider: "zai", Model: "glm"}, "zai"); err != nil || got != "file-key" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := DeleteSavedModelKey("f"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, CredentialFileName)); !os.IsNotExist(err) {
		t.Fatalf("fallback file still present after delete: %v", err)
	}
}
