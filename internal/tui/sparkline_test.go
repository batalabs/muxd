// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "testing"

func TestSparkline_BasicShape(t *testing.T) {
	// Five samples, all the same — should render as five identical chars.
	out := Sparkline([]int{100, 100, 100, 100, 100}, 5)
	if len(out) == 0 {
		t.Fatal("Sparkline returned empty for non-empty input")
	}
}

func TestSparkline_VaryingHeights(t *testing.T) {
	// Min should be ▁, max should be █.
	out := Sparkline([]int{0, 100}, 2)
	r := []rune(out)
	if len(r) < 2 {
		t.Fatalf("expected at least 2 runes, got %q", out)
	}
	if r[0] != '▁' {
		t.Errorf("first rune should be lowest block, got %q", r[0])
	}
	if r[1] != '█' {
		t.Errorf("last rune should be highest block, got %q", r[1])
	}
}

func TestSparkline_EmptyInput(t *testing.T) {
	if got := Sparkline(nil, 5); got != "" {
		t.Errorf("nil input should return empty, got %q", got)
	}
	if got := Sparkline([]int{}, 5); got != "" {
		t.Errorf("empty input should return empty, got %q", got)
	}
}
