// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/permissions"
)

// isolateConfig points the user home at a temp dir so SavePreferences
// never touches the real config file.
func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

func TestModel_HandlePermissionsCommand_RollsBackOnWorkerFailure(t *testing.T) {
	tests := []struct {
		name     string
		prevMode string
		want     string
	}{
		{name: "unset mode stays unset", prevMode: "", want: ""},
		{name: "explicit mode is restored", prevMode: permissions.ModeAcceptEdits, want: permissions.ModeAcceptEdits},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateConfig(t)
			srv := httptest.NewServer(nil)
			client := daemon.NewDaemonClient(0)
			client.SetBaseURL(srv.URL)
			srv.Close() // SetConfig fails with a connection error

			m := Model{Daemon: client, Prefs: config.Preferences{PermissionsMode: tc.prevMode}}
			updated, cmd := m.handleSlashCommand("/permissions full-auto")
			if cmd == nil {
				t.Fatal("expected a command that applies the mode on the worker")
			}
			updated, _ = updated.(Model).Update(cmd())

			if got := updated.(Model).Prefs.PermissionsMode; got != tc.want {
				t.Errorf("in-memory mode = %q, want %q", got, tc.want)
			}
			saved := config.LoadPreferences()
			if saved.PermissionsMode != tc.want {
				t.Errorf("saved mode = %q, want %q", saved.PermissionsMode, tc.want)
			}
		})
	}
}

// TestModel_ConfigSet_DoesNotEchoSecrets checks that setting an API key
// through /config set never shows the key in the transcript.
func TestModel_ConfigSet_DoesNotEchoSecrets(t *testing.T) {
	isolateConfig(t)
	const secret = "sk-ant-secret-0123456789abcdef"
	for _, key := range []string{"anthropic.api_key", "openai.api_key"} {
		t.Run(key, func(t *testing.T) {
			m := newTestModel(t)
			m.Prefs = config.DefaultPreferences()
			_, cmd := m.handleSlashCommand("/config set " + key + " " + secret)
			if got := scrollbackText(t, cmd); strings.Contains(got, secret) {
				t.Errorf("transcript shows the key: %q", got)
			}
		})
	}
}

func TestModel_PermissionsCommand_explainsSessionOnlyApproval(t *testing.T) {
	m := newTestModel(t)
	_, cmd := m.handleSlashCommand("/permissions")
	got := scrollbackText(t, cmd)
	for _, want := range []string{"saved default", "don't ask again for edits in this session", "only the current session"} {
		if !strings.Contains(got, want) {
			t.Errorf("/permissions output missing %q:\n%s", want, got)
		}
	}
}
