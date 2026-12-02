// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/batalabs/muxd/internal/permissions"
)

// Grouped returns all preferences organized into named groups.
// Values are display-ready: API keys are masked, empty values show defaults.
func (p Preferences) Grouped() []ConfigGroup {
	all := p.entryMap()
	defaults := DefaultPreferences().entryMap()

	var groups []ConfigGroup
	for _, def := range ConfigGroupDefs {
		var entries []PrefEntry
		for _, key := range def.Keys {
			val := all[key]
			defVal := defaults[key]
			entries = append(entries, PrefEntry{
				Key:   key,
				Value: AnnotateValue(val, defVal),
			})
		}
		groups = append(groups, ConfigGroup{Name: def.Name, Entries: entries})
	}
	return groups
}

// GroupByName returns entries for a single config group, or nil if not found.
func (p Preferences) GroupByName(name string) *ConfigGroup {
	for _, g := range p.Grouped() {
		if g.Name == name {
			return &g
		}
	}
	return nil
}

// entryMap returns all preference entries as a key->value map.
func (p Preferences) entryMap() map[string]string {
	m := make(map[string]string)
	for _, e := range p.All() {
		m[e.Key] = e.Value
	}
	return m
}

// All returns all preference entries as a flat list.
func (p Preferences) All() []PrefEntry {
	return []PrefEntry{
		{"footer.tokens", strconv.FormatBool(p.FooterTokens)},
		{"footer.cost", strconv.FormatBool(p.FooterCost)},
		{"footer.cwd", strconv.FormatBool(p.FooterCwd)},
		{"footer.session", strconv.FormatBool(p.FooterSession)},
		{"footer.keybindings", strconv.FormatBool(p.FooterKeybindings)},
		{"footer.emoji", p.FooterEmoji},
		{"theme.spinner", p.Get("theme.spinner")},
		{"show_diffs", strconv.FormatBool(!p.HideDiffs)},
		{"suggestions", strconv.FormatBool(!p.HideSuggestions)},
		{"model", p.Model},
		{"model.compact", p.ModelCompact},
		{"model.title", p.ModelTitle},
		{"model.tags", p.ModelTags},
		{"model.consult", p.ModelConsult},
		{"anthropic.api_key", p.Get("anthropic.api_key")},
		{"zai.api_key", p.Get("zai.api_key")},
		{"zai.coding_plan", strconv.FormatBool(p.ZAICodingPlan)},
		{"grok.api_key", p.Get("grok.api_key")},
		{"mistral.api_key", p.Get("mistral.api_key")},
		{"openai.api_key", p.Get("openai.api_key")},
		{"google.api_key", p.Get("google.api_key")},
		{"fireworks.api_key", p.Get("fireworks.api_key")},
		{"deepinfra.api_key", p.Get("deepinfra.api_key")},
		{"brave.api_key", p.Get("brave.api_key")},
		{"textbelt.api_key", p.Get("textbelt.api_key")},
		{"scheduler.allowed_tools", p.SchedulerAllowedTools},
		{"tools.disabled", p.ToolsDisabled},
		{"ollama.url", p.OllamaURL},
		{"daemon.bind_address", p.DaemonBindAddress},
		{"daemon.auth_token", p.Get("daemon.auth_token")},
		{"mobile.models", p.mobileModelsDisplay()},
	}
}

// mobileModelsDisplay returns a human-readable summary of mobile_models.
func (p Preferences) mobileModelsDisplay() string {
	if len(p.MobileModels) == 0 {
		return "(using defaults — add mobile_models array to config.json to override)"
	}
	return fmt.Sprintf("%d models configured", len(p.MobileModels))
}

// Get returns the display value for a single preference key.
func (p Preferences) Get(key string) string {
	if spec, ok := secretSpecFor(key); ok {
		return secretDisplay(p, spec)
	}
	switch key {
	case "footer.tokens":
		return strconv.FormatBool(p.FooterTokens)
	case "footer.cost":
		return strconv.FormatBool(p.FooterCost)
	case "footer.cwd":
		return strconv.FormatBool(p.FooterCwd)
	case "footer.session":
		return strconv.FormatBool(p.FooterSession)
	case "footer.keybindings":
		return strconv.FormatBool(p.FooterKeybindings)
	case "footer.emoji":
		return p.FooterEmoji
	case "theme.spinner":
		if p.SpinnerStyle == "" {
			return "mini-dot"
		}
		return p.SpinnerStyle
	case "show_diffs":
		return strconv.FormatBool(!p.HideDiffs)
	case "suggestions":
		return strconv.FormatBool(!p.HideSuggestions)
	case "model":
		return p.Model
	case "model.compact":
		return p.ModelCompact
	case "model.title":
		return p.ModelTitle
	case "model.tags":
		return p.ModelTags
	case "model.consult":
		return p.ModelConsult
	case "zai.coding_plan":
		return strconv.FormatBool(p.ZAICodingPlan)
	case "scheduler.allowed_tools":
		return p.SchedulerAllowedTools
	case "tools.disabled":
		return p.ToolsDisabled
	case "tools.ask_user":
		if p.ToolsAskUser != nil && !*p.ToolsAskUser {
			return "false"
		}
		return "true"
	case "permissions.mode":
		if p.PermissionsMode == "" {
			return "ask"
		}
		return p.PermissionsMode
	case "ollama.url":
		return p.OllamaURL
	case "daemon.bind_address":
		return p.DaemonBindAddress
	case "mobile.models":
		return p.mobileModelsDisplay()
	default:
		return ""
	}
}

// Set updates a single preference key to the given value.
func (p *Preferences) Set(key, value string) error {
	value = SanitizeValue(value)
	if spec, ok := secretSpecFor(key); ok {
		return p.setSecret(spec, value)
	}
	switch key {
	case "footer.tokens":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.FooterTokens = b
	case "footer.cost":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.FooterCost = b
	case "footer.cwd":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.FooterCwd = b
	case "footer.session":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.FooterSession = b
	case "footer.keybindings":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.FooterKeybindings = b
	case "footer.emoji":
		p.FooterEmoji = ResolveEmoji(value)
	case "theme.spinner":
		norm, ok := NormalizeSpinnerStyle(value)
		if !ok {
			return fmt.Errorf("invalid spinner style: %s", value)
		}
		p.SpinnerStyle = norm
	case "show_diffs":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.HideDiffs = !b
	case "suggestions":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.HideSuggestions = !b
	case "model":
		p.Model = value
	case "model.compact":
		p.ModelCompact = value
	case "model.title":
		p.ModelTitle = value
	case "model.tags":
		p.ModelTags = value
	case "model.consult":
		p.ModelConsult = value
	case "zai.coding_plan":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.ZAICodingPlan = b
	case "scheduler.allowed_tools":
		p.SchedulerAllowedTools = value
	case "tools.disabled":
		p.ToolsDisabled = value
	case "tools.ask_user":
		b, err := ParseBoolish(value)
		if err != nil {
			return err
		}
		p.ToolsAskUser = &b
	case "permissions.mode":
		raw := strings.ToLower(strings.TrimSpace(value))
		mode := permissions.NormalizeMode(raw)
		if mode == permissions.ModeAsk && raw != "ask" && raw != "default" {
			return fmt.Errorf("unknown permissions mode: %s (use ask, accept-edits, or full-auto)", value)
		}
		p.PermissionsMode = mode
	case "ollama.url":
		p.OllamaURL = value
	case "daemon.bind_address":
		p.DaemonBindAddress = value
	case "mobile.models":
		return fmt.Errorf("mobile.models is read-only via /config set — edit config.json directly to configure mobile model overrides")
	default:
		return fmt.Errorf("unknown key: %s", key)
	}
	return nil
}

// ParseAllowedIDs parses a comma-separated list of int64 user IDs.
func ParseAllowedIDs(s string) ([]int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		id, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid user ID %q: %w", p, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ParseBoolish parses a boolean-like string value.
func ParseBoolish(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "true", "on", "yes", "1":
		return true, nil
	case "false", "off", "no", "0":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean value: %s (use true/false, on/off, yes/no)", s)
	}
}

// DisabledToolsSet parses tools.disabled into a normalized set.
// Format: comma-separated tool names (e.g. "sms_send,web_fetch").
// Also includes ask_user when tools.ask_user is false.
func (p Preferences) DisabledToolsSet() map[string]bool {
	out := map[string]bool{}
	raw := strings.TrimSpace(p.ToolsDisabled)
	if raw != "" {
		for _, part := range strings.Split(raw, ",") {
			name := strings.ToLower(strings.TrimSpace(part))
			if name == "" {
				continue
			}
			out[name] = true
		}
	}
	if p.ToolsAskUser != nil && !*p.ToolsAskUser {
		out["ask_user"] = true
	}
	return out
}

// ScheduledAllowedToolsSet parses scheduler.allowed_tools into a normalized set.
// Empty value falls back to a safe default allowlist.
func (p Preferences) ScheduledAllowedToolsSet() map[string]bool {
	out := map[string]bool{}
	raw := strings.TrimSpace(p.SchedulerAllowedTools)
	if raw == "" {
		for _, name := range []string{
			"file_read", "grep", "list_files", "git_status",
			"web_search", "web_fetch", "todo_read",
		} {
			out[name] = true
		}
		return out
	}
	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		out[name] = true
	}
	return out
}
