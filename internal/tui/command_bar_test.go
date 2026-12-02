// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "testing"

func TestCommandBar_OpensWithEmptyInput(t *testing.T) {
	m := Model{input: "", commandBarActive: false}
	updated := openCommandBar(m)
	if !updated.commandBarActive {
		t.Error("commandBarActive should be true after openCommandBar")
	}
	if updated.commandBarInput != "" {
		t.Errorf("commandBarInput should start empty, got %q", updated.commandBarInput)
	}
}

func TestCommandBar_EscClosesIt(t *testing.T) {
	m := Model{commandBarActive: true, commandBarInput: "co"}
	updated := closeCommandBar(m)
	if updated.commandBarActive {
		t.Error("commandBarActive should be false after close")
	}
	if updated.commandBarInput != "" {
		t.Error("commandBarInput should be cleared on close")
	}
}

func TestCommandBar_SubmitProducesSlashCommand(t *testing.T) {
	m := Model{commandBarActive: true, commandBarInput: "cost"}
	updated, cmd := commandBarSubmit(m)
	if updated.commandBarActive {
		t.Error("commandBarActive should be cleared after submit")
	}
	if cmd != "/cost" {
		t.Errorf("expected /cost, got %q", cmd)
	}
	if len(updated.commandBarHistory) != 1 || updated.commandBarHistory[0] != "cost" {
		t.Errorf("history should have 'cost', got %v", updated.commandBarHistory)
	}
}

func TestCommandBar_SubmitPreservesLeadingSlash(t *testing.T) {
	m := Model{commandBarActive: true, commandBarInput: "/cost"}
	_, cmd := commandBarSubmit(m)
	if cmd != "/cost" {
		t.Errorf("expected /cost (no double-slash), got %q", cmd)
	}
}
