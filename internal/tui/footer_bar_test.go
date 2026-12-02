// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/config"
)

func TestModel_RenderHintRow(t *testing.T) {
	tests := []struct {
		name    string
		model   Model
		want    []string
		notWant []string
	}{
		{
			name:  "idle shows the shortcuts hint and the model",
			model: Model{width: 100, modelLabel: "sonnet", chatMode: ModeCode},
			want:  []string{"? for shortcuts", "sonnet"},
		},
		{
			name:  "running turn hints at interrupt",
			model: Model{width: 100, turnActive: true},
			want:  []string{"esc to interrupt"},
		},
		{
			name:    "armed quit asks for a second Ctrl+C",
			model:   Model{width: 100, quitArmedAt: time.Now()},
			want:    []string{"Press Ctrl+C again to exit"},
			notWant: []string{"? for shortcuts"},
		},
		{
			name:  "expired quit arm falls back to the default hint",
			model: Model{width: 100, quitArmedAt: time.Now().Add(-time.Minute)},
			want:  []string{"? for shortcuts"},
		},
		{
			name:  "thinking budget chip",
			model: Model{width: 120, thinkingDisplay: true, Prefs: config.Preferences{ThinkingBudget: 4096}},
			want:  []string{"thinking 4k"},
		},
		{
			name:    "no thinking chip without a budget or with display off",
			model:   Model{width: 120, thinkingDisplay: false, Prefs: config.Preferences{ThinkingBudget: 4096}},
			notWant: []string{"thinking"},
		},
		{
			name:  "non-default modes are named",
			model: Model{width: 140, chatMode: ModeAsk, Prefs: config.Preferences{PermissionsMode: "accept-edits"}},
			want:  []string{"ask mode", "accept edits"},
		},
		{
			name:  "context left after a reply",
			model: Model{width: 140, modelLabel: "m", lastInputTokens: 32_000},
			want:  []string{"75% context left"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ansi.Strip(tc.model.renderHintRow())
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in %q", w, got)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in %q", w, got)
				}
			}
		})
	}
}

func TestModel_RenderHintRow_FitsWidth(t *testing.T) {
	m := Model{
		modelLabel:      "a-very-long-model-label-for-testing",
		thinkingDisplay: true,
		lastInputTokens: 1000,
		chatMode:        ModeArchitect,
		Prefs:           config.Preferences{ThinkingBudget: 8000, PermissionsMode: "full-auto"},
	}
	for _, w := range []int{40, 60, 80, 120} {
		m.width = w
		for _, line := range strings.Split(m.renderHintRow(), "\n") {
			if got := ansi.StringWidth(line); got > w {
				t.Errorf("width %d: status line is %d cells: %q", w, got, ansi.Strip(line))
			}
		}
	}
}

func TestFormatThinkingBudget(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{4096, "4k"},
		{16384, "16k"},
		{512, "512"},
		{0, "0"},
		{1000, "1k"},
		{32768, "32k"},
	}
	for _, c := range cases {
		got := formatThinkingBudget(c.in)
		if got != c.want {
			t.Errorf("formatThinkingBudget(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestModel_RenderHintRow_GapAboveStatus(t *testing.T) {
	tests := []struct {
		name    string
		height  int
		wantGap bool
	}{
		{"normal terminal has a blank row above the status", 36, true},
		{"size not known yet keeps the gap", 0, true},
		{"short terminal drops the gap", 10, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{width: 100, height: tc.height}
			rows := strings.Split(ansi.Strip(m.renderHintRow()), "\n")
			gap := strings.TrimSpace(rows[0]) == ""
			if gap != tc.wantGap {
				t.Fatalf("gap = %v, want %v; rows %q", gap, tc.wantGap, rows)
			}
		})
	}
}
