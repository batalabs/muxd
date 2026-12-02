// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/permissions"
)

// TestModel_View_NarrowWidths renders every bottom-area state at widths a
// terminal can report before and after its first WindowSizeMsg.
func TestModel_View_NarrowWidths(t *testing.T) {
	states := []struct {
		name  string
		setup func(m Model) Model
	}{
		{"idle", func(m Model) Model { return m }},
		{"typing wide runes", func(m Model) Model {
			m.input = strings.Repeat("漢🙂", 40) + "\nsecond line"
			m.inputCursor = len([]rune(m.input))
			return m
		}},
		{"shortcuts", func(m Model) Model { m.showShortcuts = true; return m }},
		{"slash suggestions", func(m Model) Model { m.input, m.inputCursor = "/", 1; return m }},
		{"working with a running tool", func(m Model) Model {
			m.turnActive, m.turnStartTime = true, time.Now()
			m.startTool("bash", map[string]any{"command": strings.Repeat("x", 200)})
			return m
		}},
		{"permission dialog", func(m Model) Model {
			next, _ := m.handleAskUser(AskUserMsg{AskID: "a", Prompt: permissions.FormatPrompt("file_edit",
				map[string]any{"path": "a.go", "old_string": strings.Repeat("old ", 50), "a_very_long_field_name_for_the_preview": "v"})})
			return next.(Model)
		}},
		{"unknown tool permission", func(m Model) Model {
			next, _ := m.handleAskUser(AskUserMsg{AskID: "a", Prompt: permissions.FormatPrompt("web_fetch",
				map[string]any{"a_very_long_field_name_for_the_preview_row": "https://example.com"})})
			return next.(Model)
		}},
		{"question", func(m Model) Model {
			next, _ := m.handleAskUser(AskUserMsg{AskID: "q", Prompt: "Which port?"})
			return next.(Model)
		}},
	}
	for _, st := range states {
		for _, w := range []int{0, 1, 10} {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			m.width, m.height = w, w
			m = st.setup(m)
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s at width %d panicked: %v", st.name, w, r)
					}
				}()
				_ = m.View()
			}()
		}
	}
}
