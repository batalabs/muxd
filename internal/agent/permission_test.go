// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/permissions"
)

func TestService_SessionPermissionMode(t *testing.T) {
	tests := []struct {
		name     string
		saved    string
		override string
		want     string
	}{
		{name: "no override uses the saved mode", saved: permissions.ModeAsk, want: permissions.ModeAsk},
		{name: "unset saved mode is ask", saved: "", want: permissions.ModeAsk},
		{name: "accept-edits override loosens ask", saved: permissions.ModeAsk, override: permissions.ModeAcceptEdits, want: permissions.ModeAcceptEdits},
		{name: "override never tightens full-auto", saved: permissions.ModeFullAuto, override: permissions.ModeAcceptEdits, want: permissions.ModeFullAuto},
		{name: "clearing the override restores the saved mode", saved: permissions.ModeAsk, override: "", want: permissions.ModeAsk},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{prefs: config.Preferences{PermissionsMode: tc.saved}}
			if err := svc.SetSessionPermissionMode(tc.override); err != nil {
				t.Fatal(err)
			}
			if got := svc.permissionMode(); got != tc.want {
				t.Errorf("permissionMode() = %q, want %q", got, tc.want)
			}
			if svc.prefs.PermissionsMode != tc.saved {
				t.Errorf("saved mode changed to %q", svc.prefs.PermissionsMode)
			}
		})
	}
}

func TestService_SessionPermissionModeSurvivesPreferenceChanges(t *testing.T) {
	svc := &Service{prefs: config.Preferences{PermissionsMode: permissions.ModeAsk}}
	if err := svc.SetSessionPermissionMode(permissions.ModeAcceptEdits); err != nil {
		t.Fatal(err)
	}
	svc.SetPreferences(config.Preferences{PermissionsMode: permissions.ModeAsk})
	if got := svc.permissionMode(); got != permissions.ModeAcceptEdits {
		t.Errorf("permissionMode() after SetPreferences = %q, want accept-edits", got)
	}
	if got := svc.SessionPermissionMode(); got != permissions.ModeAcceptEdits {
		t.Errorf("SessionPermissionMode() = %q", got)
	}
}

func TestService_SetSessionPermissionModeRejectsOtherModes(t *testing.T) {
	for _, mode := range []string{permissions.ModeAsk, "yolo", "nonsense"} {
		t.Run(mode, func(t *testing.T) {
			svc := &Service{}
			if err := svc.SetSessionPermissionMode(mode); err == nil {
				t.Fatalf("SetSessionPermissionMode(%q) succeeded", mode)
			}
			if got := svc.SessionPermissionMode(); got != "" {
				t.Errorf("override = %q, want none", got)
			}
		})
	}
}

func TestService_SessionFullAutoLoosensButNeverTightens(t *testing.T) {
	tests := []struct{ saved, override, want string }{
		{permissions.ModeAsk, permissions.ModeFullAuto, permissions.ModeFullAuto},
		{permissions.ModeAcceptEdits, permissions.ModeFullAuto, permissions.ModeFullAuto},
		{permissions.ModeFullAuto, permissions.ModeAcceptEdits, permissions.ModeFullAuto},
		{permissions.ModeAcceptEdits, "", permissions.ModeAcceptEdits},
	}
	for _, tt := range tests {
		t.Run(tt.saved+" with "+tt.override, func(t *testing.T) {
			svc := &Service{prefs: config.Preferences{PermissionsMode: tt.saved}}
			if err := svc.SetSessionPermissionMode(tt.override); err != nil {
				t.Fatal(err)
			}
			if got := svc.permissionMode(); got != tt.want {
				t.Errorf("permissionMode() = %q, want %q", got, tt.want)
			}
		})
	}
}
