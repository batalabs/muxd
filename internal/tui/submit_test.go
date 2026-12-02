// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "testing"

// TestSubmitToAgent_NoPanicOnNilSession is a regression test for the hub-mode
// crash where a user submitted a message before picking a node, causing
// m.Session.ID to nil-deref in stagePendingAttachments.
//
// Reported as a panic in runRemote (hub branch) on first submit.
// Bug originated in commit d3b17ba4 (file-transfer feature, 2026-05-17),
// surfaced when testing the Phase 1 reasoning branch against a hub.
func TestSubmitToAgent_NoPanicOnNilSession(t *testing.T) {
	m := Model{
		hubBaseURL: "http://example:4097",
		Session:    nil,
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("submitToAgent panicked on nil Session: %v", r)
		}
	}()
	_, _ = m.submitToAgent("hello")
}
