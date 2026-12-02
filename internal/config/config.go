// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ProviderEnvVars maps provider names to their environment variable names.
var ProviderEnvVars = map[string]string{
	"anthropic": "ANTHROPIC_API_KEY",
	"zai":       "ZAI_API_KEY",
	"grok":      "XAI_API_KEY",
	"mistral":   "MISTRAL_API_KEY",
	"openai":    "OPENAI_API_KEY",
	"google":    "GOOGLE_API_KEY",
	"fireworks": "FIREWORKS_API_KEY",
	"deepinfra": "DEEPINFRA_API_KEY",
}

// KnownProviders lists valid provider names for validation.
var KnownProviders = []string{"anthropic", "zai", "grok", "mistral", "openai", "google", "ollama", "fireworks", "deepinfra"}

// configDirOverride is set by tests to redirect ConfigDir.
var configDirOverride string

// ConfigDir returns the config directory for muxd.
func ConfigDir() string {
	if configDirOverride != "" {
		return configDirOverride
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "muxd")
}

// DataDir returns ~/.local/share/muxd, creating it if needed.
func DataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".local", "share", "muxd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// LoadProviderAPIKey resolves an API key for the given provider using:
//  1. Environment variable (e.g. ANTHROPIC_API_KEY, OPENAI_API_KEY)
//  2. The credential-store key of the active saved model (Models page)
//  3. The provider-wide key saved with /config set (credential store)
//  4. The credential-store key of another saved model for the provider
//
// Ollama returns empty string (no key needed).
func LoadProviderAPIKey(prefs Preferences, providerName string) (string, error) {
	if providerName == "ollama" {
		return "", nil
	}
	if envVar, ok := ProviderEnvVars[providerName]; ok {
		if key := strings.TrimSpace(os.Getenv(envVar)); key != "" {
			return key, nil
		}
	}
	// A key saved for the active entry on the built-in Hub's Models page wins
	// over the provider-wide key, which in turn wins over other entries' keys.
	if key := savedModelKey(prefs, providerName, true); key != "" {
		return key, nil
	}
	if key := PrefsProviderKey(prefs, providerName); key != "" {
		return key, nil
	}
	if key := savedModelKey(prefs, providerName, false); key != "" {
		return key, nil
	}
	return "", fmt.Errorf("no API key found for %s: set %s or use /config set %s.api_key <key>",
		providerName, ProviderEnvVars[providerName], providerName)
}

// PrefsProviderKey returns the provider-wide key saved with /config set,
// ignoring environment variables and saved-model keys.
func PrefsProviderKey(prefs Preferences, providerName string) string {
	return StoredSecret(prefs, providerName+".api_key")
}

// ResolveAPIKeySource returns the source of the API key for display purposes.
// Returns "env", "config" (saved with /config set), or "" if not found.
func ResolveAPIKeySource(prefs Preferences, providerName string) string {
	envVar, ok := ProviderEnvVars[providerName]
	if !ok {
		return ""
	}
	if strings.TrimSpace(os.Getenv(envVar)) != "" {
		return "env"
	}
	if PrefsProviderKey(prefs, providerName) != "" {
		return "config"
	}
	return ""
}
