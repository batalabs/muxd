// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/domain"
)

func TestModel_OpenDashboard(t *testing.T) {
	tests := []struct {
		name      string
		hubURL    string
		openErr   error
		noOpener  bool
		wantURL   string
		want      []string
		notWant   []string
		viaSlash  bool
		wantCalls int
	}{
		{name: "built-in Hub opens the signed-in local dashboard", want: []string{"Opened the dashboard"}, wantCalls: 1},
		{name: "shared Hub opens its HTTPS address", hubURL: "https://hub.example.com", wantURL: "https://hub.example.com", want: []string{"Opened the dashboard", "https://hub.example.com"}, wantCalls: 1},
		{name: "slash command does the same", viaSlash: true, want: []string{"Opened the dashboard"}, wantCalls: 1},
		{name: "local failure points at muxd dashboard", openErr: errors.New("no browser"), want: []string{"Could not open the dashboard", "no browser", "muxd dashboard"}, wantCalls: 1},
		{name: "shared failure shows the address to open", hubURL: "https://hub.example.com", wantURL: "https://hub.example.com", openErr: errors.New("no browser"), want: []string{"https://hub.example.com"}, wantCalls: 1},
		{name: "no opener explains how", noOpener: true, want: []string{"muxd dashboard"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			var gotURL string
			m := Model{width: 100, hubBaseURL: tc.hubURL, Session: &domain.Session{ID: "s"}}
			if !tc.noOpener {
				m.SetDashboardOpener(func(u string) error { calls++; gotURL = u; return tc.openErr })
			}
			var cmd tea.Cmd
			if tc.viaSlash {
				_, cmd = m.handleSlashCommand("/dashboard")
			} else {
				_, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyF4})
			}
			got := ""
			for _, msg := range runCmds(t, cmd) {
				if dm, ok := msg.(dashboardOpenedMsg); ok {
					_, out := m.Update(dm)
					got += scrollbackText(t, out)
					continue
				}
				if av, ok := msg.(AppendViewMsg); ok {
					got += av.Text
				}
			}
			got = ansi.Strip(got)
			if calls != tc.wantCalls || gotURL != tc.wantURL {
				t.Errorf("opener calls=%d url=%q, want %d %q", calls, gotURL, tc.wantCalls, tc.wantURL)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in %q", w, got)
				}
			}
			if strings.Contains(got, "token=") || strings.Contains(got, "/local/dashboard") {
				t.Errorf("notice leaked a sign-in link: %q", got)
			}
		})
	}
}

func TestDashboardInHelpAndStart(t *testing.T) {
	if _, ok := domain.FindCommand("/dashboard"); !ok {
		t.Fatal("/dashboard is not a known command")
	}
	found := false
	for _, k := range keyBindings {
		found = found || k.Keys == "F4"
	}
	if !found {
		t.Error("F4 is missing from the key bindings")
	}
	if !strings.Contains(ansi.Strip(renderWelcomeCard(welcomeCard{}, 100)), "/dashboard") {
		t.Error("the start screen should list /dashboard")
	}
}
