// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/config"
	"github.com/charmbracelet/x/term"
)

// knownProviders lists supported providers and their config key prefixes.
var knownProviders = []string{
	"zai", "fireworks", "anthropic", "openai", "google", "grok",
	"mistral", "deepinfra", "ollama",
}

// providerNeedsKey lists supported providers and whether they need an API
// key. Keys are saved in the credential store under "<provider>.api_key".
var providerNeedsKey = map[string]bool{
	"zai":       true,
	"fireworks": true,
	"anthropic": true,
	"openai":    true,
	"google":    true,
	"grok":      true,
	"mistral":   true,
	"deepinfra": true,
	"ollama":    false,
}

// providerBaseURL maps provider name to API base URL for key testing.
var providerBaseURL = map[string]string{
	"zai":       "https://api.z.ai/v1",
	"fireworks": "https://api.fireworks.ai/inference/v1",
	"anthropic": "https://api.anthropic.com",
	"openai":    "https://api.openai.com/v1",
	"google":    "https://generativelanguage.googleapis.com/v1beta",
	"grok":      "https://api.x.ai/v1",
	"mistral":   "https://api.mistral.ai/v1",
	"deepinfra": "https://api.deepinfra.com/v1/openai",
	"ollama":    "http://localhost:11434",
}

// ConfigureWorkerModels configures native models on the worker host.
func ConfigureWorkerModels() error {
	if term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
		return configureLocalPicker()
	}
	return configureWorker()
}

// configureWorker prompts for this worker's provider, credential and model
// when stdin is not a terminal (scripts and pipes).
func configureWorker() error {
	r := bufio.NewReader(os.Stdin)
	theme := cliui.New(os.Stdout)
	colors := newPromptColors()

	fmt.Println()
	fmt.Println("  " + theme.Title.Render("muxd  /  Worker models"))
	fmt.Println()

	prefs := config.LoadPreferences()

	fmt.Println()
	fmt.Printf("  %s── Provider ──────────────────────%s\n", colors.dim, colors.reset)
	theme.Row(os.Stdout, "2  OpenAI API key", "Use OpenAI API billing")
	theme.Row(os.Stdout, "3  Ollama", "Use a local model")
	fmt.Println("  " + theme.Muted.Render("You can also type a provider name."))
	fmt.Println("  " + theme.Muted.Render(strings.Join(knownProviders, "  ·  ")))
	answer := prompt(r, "  "+theme.Accent.Render("›")+" Provider or number", savedWorkerProvider(prefs))
	provider, err := resolveWorkerProvider(strings.ToLower(answer))
	if err != nil {
		return err
	}
	prefs.LocalModels = localSetupModels(prefs)
	prefs.Model = prefs.LocalModels[provider]
	model, err := promptProviderSettings(r, &prefs, provider, prefs.Model)
	if err != nil {
		return err
	}
	prefs.Provider, prefs.Model = provider, model
	prefs.LocalModels[provider] = model

	fmt.Println()
	if err := config.SavePreferences(prefs); err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	fmt.Printf("  %s✓%s Configuration saved to %s\n", colors.green, colors.reset, config.ConfigFilePath())

	fmt.Println()
	offerConnectionTest(r, prefs, colors)
	fmt.Println("  " + theme.Accent.Render("✓  Saved") + "  Restart the worker to load the updated settings.")
	return nil
}

// promptColors holds ANSI codes for prompt output, empty when stdout is not a
// terminal or NO_COLOR is set.
type promptColors struct{ dim, green, red, reset string }

func newPromptColors() promptColors {
	if !term.IsTerminal(os.Stdout.Fd()) || os.Getenv("NO_COLOR") != "" {
		return promptColors{}
	}
	return promptColors{dim: "\033[2m", green: "\033[32m", red: "\033[31m", reset: "\033[0m"}
}

// savedWorkerProvider is the provider to offer as the default: the saved
// provider, else the prefix of a saved "provider/model".
func savedWorkerProvider(prefs config.Preferences) string {
	if prefs.Provider != "" {
		return prefs.Provider
	}
	if idx := strings.Index(prefs.Model, "/"); idx > 0 {
		return prefs.Model[:idx]
	}
	return ""
}

// resolveWorkerProvider maps a menu number or provider name to a supported
// worker provider.
func resolveWorkerProvider(answer string) (string, error) {
	switch answer {
	case "2":
		answer = "openai"
	case "3":
		answer = "ollama"
	}
	if answer == "" {
		return "", fmt.Errorf("provider is required")
	}
	if _, ok := providerNeedsKey[answer]; !ok || answer == "google" {
		return "", fmt.Errorf("choose a supported worker provider")
	}
	return answer, nil
}

// offerConnectionTest asks whether to check the saved credential or Ollama
// connection, and reports the result.
func offerConnectionTest(r *bufio.Reader, prefs config.Preferences, colors promptColors) {
	label := "  ? Test API key? (Y/n)"
	if prefs.Provider == "ollama" {
		label = "  ? Test Ollama connection? (Y/n)"
	}
	if strings.ToLower(prompt(r, label, "Y")) == "n" {
		return
	}
	fmt.Print("  Checking connection... ")
	if err := testAPIKey(prefs); err != nil {
		fmt.Printf("%s✗ %v%s\n", colors.red, err, colors.reset)
	} else {
		fmt.Printf("%s✓ Valid%s\n", colors.green, colors.reset)
	}
}

func promptProviderSettings(r *bufio.Reader, prefs *config.Preferences, provider, savedModel string) (string, error) {
	if provider == "ollama" {
		prefs.OllamaURL = prompt(r, "  ? Ollama URL", prefs.OllamaURL)
	} else {
		if !providerNeedsKey[provider] {
			fmt.Printf("  Unknown provider %q. Enter an API key to continue.\n", provider)
		}
		masked := maskKey(getKey(*prefs, provider))
		apiKey := promptSecret(r, "  ? API key", masked)
		if apiKey != "" && apiKey != masked {
			if err := setKey(prefs, provider, apiKey); err != nil {
				return "", fmt.Errorf("saving the %s API key: %w", provider, err)
			}
		}
	}
	model := prompt(r, "  ? Model", savedModel)
	if model == "" {
		return "", fmt.Errorf("model is required for %s", provider)
	}
	return model, nil
}

// prompt reads a line from stdin, returning default if input is empty.
func prompt(r *bufio.Reader, label, defaultVal string) string {
	if defaultVal != "" {
		fmt.Printf("%s [%s]: ", label, defaultVal)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, _ := r.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return defaultVal
	}
	return line
}

// promptSecret reads a line, showing masked default. Input is not hidden
// (keeping it simple for SSH compatibility).
func promptSecret(r *bufio.Reader, label, maskedDefault string) string {
	if maskedDefault != "" {
		fmt.Printf("%s [%s]: ", label, maskedDefault)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, _ := r.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		// Return empty to signal "keep existing"
		return maskedDefault
	}
	return line
}

// maskKey shows first 4 and last 4 chars of a key.
func maskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 12 {
		return "****"
	}
	return key[:4] + "****" + key[len(key)-4:]
}

// getKey returns the API key saved for a provider, ignoring environment
// variables. Ollama and unknown providers have none.
func getKey(prefs config.Preferences, provider string) string {
	return config.StoredSecret(prefs, provider+".api_key")
}

// setKey saves a provider's API key in the credential store. An unknown
// provider is an error so a key is never silently dropped.
func setKey(prefs *config.Preferences, provider, value string) error {
	key := provider + ".api_key"
	if !config.IsSecretKey(key) {
		return fmt.Errorf("unknown provider %q", provider)
	}
	return prefs.Set(key, value)
}
