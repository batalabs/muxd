// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"strings"
)

// SanitizeValue strips null bytes, ASCII control characters (< 32 except
// \n and \t), and DEL (0x7F) from a string value and trims surrounding
// whitespace. API keys and secrets should never contain control characters;
// these typically sneak in through clipboard paste artifacts.
func SanitizeValue(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < 32 && r != '\n' && r != '\t') || r == 0x7F {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

// isSensitiveKey returns true for config keys whose values should be sanitized
// (API keys, secrets, tokens, client IDs -anything that may be pasted).
func isSensitiveKey(key string) bool {
	return strings.HasSuffix(key, ".api_key") ||
		strings.HasSuffix(key, ".api_secret") ||
		strings.HasSuffix(key, ".bearer_token") ||
		strings.HasSuffix(key, ".client_id") ||
		strings.HasSuffix(key, ".client_secret") ||
		strings.HasSuffix(key, ".access_token") ||
		strings.HasSuffix(key, ".refresh_token") ||
		strings.HasSuffix(key, ".bot_token")
}

// sanitizePreferences strips control characters from all string fields in
// an already-loaded Preferences struct. Returns true if any field was modified.
func sanitizePreferences(p *Preferences) bool {
	changed := false
	sanitize := func(s *string) {
		cleaned := SanitizeValue(*s)
		if cleaned != *s {
			*s = cleaned
			changed = true
		}
	}
	sanitize(&p.Model)
	sanitize(&p.ModelCompact)
	sanitize(&p.ModelTitle)
	sanitize(&p.ModelTags)
	sanitize(&p.ModelConsult)
	sanitize(&p.Provider)
	sanitize(&p.SchedulerAllowedTools)
	sanitize(&p.ToolsDisabled)
	sanitize(&p.OllamaURL)
	sanitize(&p.DaemonBindAddress)
	for _, spec := range secretSpecs {
		sanitize(spec.field(p))
	}
	sanitize(&p.FooterEmoji)
	sanitize(&p.SpinnerStyle)
	return changed
}

// MaskKey masks an API key for display, showing only the last 4 characters.
func MaskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}
