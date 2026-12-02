// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package prompts

import (
	"strings"
	"testing"
)

func TestRenderPreservesLiteralInput(t *testing.T) {
	const subject = "caf\u00e9 @private.md\n{{.Value}} $HOME"
	value, err := Render("review@1", subject)
	if err != nil || !strings.HasSuffix(value, subject) || !strings.Contains(value, "Keep the workspace unchanged.") {
		t.Fatal("rendered prompt lost its inputs or read-only intent")
	}
	if alias, err := Render("review", subject); err != nil || alias != value {
		t.Fatal("unversioned prompt must resolve to the current version")
	}
}

func TestRenderValidatesInputs(t *testing.T) {
	for _, entry := range []struct{ id, input string }{{"invalid", "target"}, {"edit", " "}, {"explain", strings.Repeat("x", 1<<15)}, {"edit", "\xff"}} {
		if _, err := Render(entry.id, entry.input); err == nil {
			t.Errorf("expected invalid input to fail for %q", entry.id)
		}
	}
}
