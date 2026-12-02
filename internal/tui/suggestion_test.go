// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"testing"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
)

// TestModel_Suggestion_DroppedAfterSessionSwitch checks that a follow-up
// suggested for one session is not offered in the session opened while it
// was being fetched.
func TestModel_Suggestion_DroppedAfterSessionSwitch(t *testing.T) {
	old := suggestFetcher
	t.Cleanup(func() { suggestFetcher = old })
	suggestFetcher = func(Model, string) (string, error) { return "Run the tests", nil }

	switches := []struct {
		name     string
		switchTo func(Model) Model
	}{
		{"/new", func(m Model) Model {
			next, _ := m.handleSessionStarted(sessionStartedMsg{fromID: "s1", session: &domain.Session{ID: "s2"}})
			return next.(Model)
		}},
		{"/resume", func(m Model) Model {
			next, _ := m.handleSessionResumed(sessionResumedMsg{fromID: "s1", targetID: "s2", session: &domain.Session{ID: "s2"}})
			return next.(Model)
		}},
	}
	for _, tc := range switches {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{width: 80, Daemon: daemon.NewDaemonClient(0), Session: &domain.Session{ID: "s1"}, history: []string{"x"}}
			m, cmd := m.requestSuggestion()
			msg := cmd()
			m = tc.switchTo(m)
			next, _ := m.Update(msg)
			if got := next.(Model).suggestion; got != "" {
				t.Errorf("session s2 shows the suggestion for s1: %q", got)
			}
		})
	}
}
