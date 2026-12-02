// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

// Preferences holds user-configurable display and behavior settings.
// Persisted to ~/.config/muxd/config.json.
type Preferences struct {
	FooterTokens      bool   `json:"footer_tokens"`
	FooterCost        bool   `json:"footer_cost"`
	FooterCwd         bool   `json:"footer_cwd"`
	FooterSession     bool   `json:"footer_session"`
	FooterKeybindings bool   `json:"footer_keybindings"`
	FooterEmoji       string `json:"footer_emoji,omitempty"`
	SpinnerStyle      string `json:"spinner_style,omitempty"`
	HideDiffs         bool   `json:"hide_diffs,omitempty"`
	// HideSuggestions turns off the suggested follow-up prompt shown in the
	// terminal after each turn ("suggestions" config key).
	HideSuggestions bool              `json:"hide_suggestions,omitempty"`
	Model           string            `json:"model"`
	LocalModels     map[string]string `json:"local_models,omitempty"`
	ModelCompact    string            `json:"model_compact,omitempty"`
	ModelTitle      string            `json:"model_title,omitempty"`
	ModelTags       string            `json:"model_tags,omitempty"`
	ModelConsult    string            `json:"model_consult,omitempty"`

	// TUI pane visibility. Defaults to true on first launch; persisted on exit.
	TUIRightPaneOpen bool `json:"tui_right_pane_open"`

	// Provider settings. The API key fields hold keys in memory only: they
	// live in the credential store (see secrets.go) and are never written to
	// config.json. Read them through ProviderKey, SecretValue or StoredSecret.
	Provider              string `json:"provider,omitempty"`
	AnthropicAPIKey       string `json:"-"`
	ZAIAPIKey             string `json:"-"`
	ZAICodingPlan         bool   `json:"zai_coding_plan,omitempty"`
	GrokAPIKey            string `json:"-"`
	MistralAPIKey         string `json:"-"`
	OpenAIAPIKey          string `json:"-"`
	GoogleAPIKey          string `json:"-"`
	FireworksAPIKey       string `json:"-"`
	DeepInfraAPIKey       string `json:"-"`
	BraveAPIKey           string `json:"-"`
	TextbeltAPIKey        string `json:"-"`
	SchedulerAllowedTools string `json:"scheduler_allowed_tools,omitempty"`
	ToolsDisabled         string `json:"tools_disabled,omitempty"`
	ToolsAskUser          *bool  `json:"tools_ask_user,omitempty"`
	PermissionsMode       string `json:"permissions_mode,omitempty"`
	OllamaURL             string `json:"ollama_url,omitempty"`

	// Reasoning settings
	// ThinkingBudget is the max tokens of extended-thinking output Anthropic may
	// produce per turn. 0 disables thinking. Recommended starting point: 4096
	// for Opus/Sonnet, 0 for Haiku (no support).
	ThinkingBudget int `json:"thinking_budget,omitempty"`
	// ReasoningEffort controls OpenAI o3/o4-mini/gpt-5 reasoning depth.
	// One of: "" (auto — detect from model), "low", "medium", "high".
	ReasoningEffort string `json:"reasoning_effort,omitempty"`

	// Daemon settings
	DaemonBindAddress string `json:"daemon_bind_address,omitempty"`
	DaemonAuthToken   string `json:"-"`

	// Compaction thresholds as fractions of the model's context window.
	Tier1Percent     float64 `json:"tier1_percent"`
	Tier3Percent     float64 `json:"tier3_percent"`
	TailTokenPercent float64 `json:"tail_token_percent"`

	// Channel credentials (for worker communication). Kept in the credential
	// store like the API keys, never in config.json.
	SlackBotToken string `json:"-"`
	SlackAppToken string `json:"-"`

	// Mobile settings
	MobileModels []MobileModel `json:"mobile_models,omitempty"`

	// stored holds the secrets as last read from or written to the
	// credential store, so SavePreferences only writes secrets changed in
	// memory and a stale copy cannot overwrite a newer key.
	stored map[string]string
}

// MobileModel is a model entry shown in the iOS model picker.
type MobileModel struct {
	ID       string `json:"id"`
	Display  string `json:"display"`
	Provider string `json:"provider"`
}

// PrefEntry holds a single key-value preference entry for display.
type PrefEntry struct {
	Key   string
	Value string
}

// ConfigGroup holds a named group of preference entries for display.
type ConfigGroup struct {
	Name    string
	Entries []PrefEntry
}

// ConfigGroupDef defines a single group with a name and its keys.
type ConfigGroupDef struct {
	Name string
	Keys []string
}

// ConfigGroupDefs defines the preference key groupings and their display order.
var ConfigGroupDefs = []ConfigGroupDef{
	{
		Name: "models",
		Keys: []string{"model", "model.compact", "model.title", "model.tags", "model.consult", "anthropic.api_key", "zai.api_key", "zai.coding_plan", "grok.api_key", "mistral.api_key", "openai.api_key", "google.api_key", "fireworks.api_key", "deepinfra.api_key", "ollama.url"},
	},
	{
		Name: "tools",
		Keys: []string{"tools.disabled", "tools.ask_user", "permissions.mode", "brave.api_key", "textbelt.api_key", "scheduler.allowed_tools"},
	},
	{
		Name: "daemon",
		Keys: []string{"daemon.bind_address", "daemon.auth_token"},
	},
	{
		Name: "theme",
		Keys: []string{"footer.tokens", "footer.cost", "footer.cwd", "footer.session", "footer.keybindings", "footer.emoji", "theme.spinner", "show_diffs", "suggestions"},
	},
	{
		// mobile.models is a JSON array — set by editing config.json directly.
		// Example entry: {"id":"glm-5.1","display":"GLM 5.1","provider":"Z.AI"}
		Name: "mobile",
		Keys: []string{"mobile.models"},
	},
}

// ConfigGroupNames returns the list of valid group names.
func ConfigGroupNames() []string {
	names := make([]string, len(ConfigGroupDefs))
	for i, g := range ConfigGroupDefs {
		names[i] = g.Name
	}
	return names
}

// ValidConfigKeys returns all config keys accepted by Set().
func ValidConfigKeys() []string {
	var keys []string
	for _, g := range ConfigGroupDefs {
		keys = append(keys, g.Keys...)
	}
	return keys
}

// DefaultPreferences returns the default set of preferences.
func DefaultPreferences() Preferences {
	return Preferences{
		FooterTokens:      true,
		FooterCost:        true,
		FooterCwd:         true,
		FooterSession:     true,
		FooterKeybindings: true,
		SpinnerStyle:      "mini-dot",
		Model:             "",
		Provider:          "",
		OllamaURL:         "",
		TUIRightPaneOpen:  true,
		Tier1Percent:      0.65,
		Tier3Percent:      0.85,
		TailTokenPercent:  0.30,
	}
}
