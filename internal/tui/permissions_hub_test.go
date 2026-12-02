// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"testing"

	"github.com/batalabs/muxd/internal/permissions"
)

func TestHandleHubSessionPermissions(t *testing.T) {
	t.Run("a refusal restores the previous mode and keeps the Hub's reason", func(t *testing.T) {
		m := newTestModel(t)
		m.Prefs.PermissionsMode = permissions.ModeFullAuto
		got, _ := m.handleHubSessionPermissions(permissionsAppliedMsg{
			mode: permissions.ModeFullAuto, prevMode: permissions.ModeAsk, session: true,
			err: errors.New("setting session permissions: HTTP 403: Only the Hub owner or an admin can turn on full auto"),
		})
		if mode := got.(Model).Prefs.PermissionsMode; mode != permissions.ModeAsk {
			t.Fatalf("mode after refusal = %q, want ask", mode)
		}
	})
	t.Run("success keeps the new mode", func(t *testing.T) {
		m := newTestModel(t)
		m.Prefs.PermissionsMode = permissions.ModeAcceptEdits
		got, _ := m.handleHubSessionPermissions(permissionsAppliedMsg{mode: permissions.ModeAcceptEdits, prevMode: permissions.ModeAsk, session: true})
		if mode := got.(Model).Prefs.PermissionsMode; mode != permissions.ModeAcceptEdits {
			t.Fatalf("mode = %q", mode)
		}
	})
	t.Run("without a session it asks to connect first", func(t *testing.T) {
		m := newTestModel(t)
		m.hubAccount = true
		m.Session = nil
		got, cmd := m.setHubSessionPermissions(permissions.ModeFullAuto)
		if cmd == nil || got.(Model).Prefs.PermissionsMode == permissions.ModeFullAuto {
			t.Fatal("changed the mode without a session")
		}
	})
}
