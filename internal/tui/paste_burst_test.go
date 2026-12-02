// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
)

// pasteText is a Windows-style paste: one key message per character.
var pasteText = strings.Repeat("The quick brown fox jumps over the lazy dog. ", 70)[:3000]

// typePaste feeds text one key at a time through Update and View, as
// Bubble Tea does, with the flush tick landing every flushEvery keys.
func typePaste(m tea.Model, text string, flushEvery int, frame func(view string)) tea.Model {
	for i, r := range text {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		view := m.View()
		if frame != nil {
			frame(view)
		}
		if i%flushEvery == flushEvery-1 {
			m, _ = m.Update(inputFlushMsg{})
			_ = m.View()
		}
	}
	m, _ = m.Update(inputFlushMsg{})
	_ = m.View()
	return m
}

func sizedModel() Model {
	m := InitialModel(nil, "test", "", "", nil, nil, false, nil, config.Preferences{}, "")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return next.(Model)
}

func TestPaste_KeystrokeBurst(t *testing.T) {
	t.Run("every character arrives, in order", func(t *testing.T) {
		got := typePaste(sizedModel(), pasteText, 20, nil).(Model)
		if got.input != pasteText {
			t.Fatalf("input has %d chars, want %d", len(got.input), len(pasteText))
		}
	})
	t.Run("keys in the middle of a burst reuse the last frame", func(t *testing.T) {
		quiet, last := 0, ""
		typePaste(sizedModel(), pasteText[:200], 20, func(view string) {
			if view == last {
				quiet++
			}
			last = view
		})
		if quiet < 150 {
			t.Fatalf("only %d of 200 keys reused the frame", quiet)
		}
	})
	t.Run("the first key of a burst still updates the screen", func(t *testing.T) {
		m := sizedModel()
		m.showShortcuts = true
		before := m.View()
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
		if next.(Model).quietKey || next.View() == before {
			t.Fatal("the key that closed the shortcuts panel was treated as quiet")
		}
	})
}

func BenchmarkPaste3000Keys(b *testing.B) {
	for range b.N {
		typePaste(sizedModel(), pasteText, 20, nil)
	}
}
