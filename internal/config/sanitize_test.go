// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"testing"
)

func TestIsSensitiveKey(t *testing.T) {
	sensitive := []string{
		"anthropic.api_key",
		"textbelt.api_key",
	}
	for _, k := range sensitive {
		if !isSensitiveKey(k) {
			t.Errorf("expected %q to be sensitive", k)
		}
	}

	notSensitive := []string{"model", "ollama.url", "footer.tokens", "scheduler.allowed_tools"}
	for _, k := range notSensitive {
		if isSensitiveKey(k) {
			t.Errorf("expected %q to NOT be sensitive", k)
		}
	}
}
