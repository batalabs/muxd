// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestService_generateAndSetTitle(t *testing.T) {
	t.Run("generates title from first user message", func(t *testing.T) {
		st := newMockStore()
		sess := &domain.Session{ID: "sess-title", Title: ""}
		st.addSession(sess)

		svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
		svc.messages = []domain.TranscriptMessage{
			{Role: "user", Content: "Help me refactor the authentication module"},
			{Role: "assistant", Content: "Sure!"},
		}

		var events []Event
		svc.generateAndSetTitle("Sure!", func(evt Event) {
			events = append(events, evt)
		})

		if sess.Title == "" {
			t.Error("expected title to be set")
		}
		if len(sess.Title) > 54 { // 50 + "..."
			t.Errorf("expected title truncated, got length %d", len(sess.Title))
		}

		var gotTitled bool
		for _, evt := range events {
			if evt.Kind == EventTitled {
				gotTitled = true
				if evt.NewTitle == "" {
					t.Error("expected non-empty NewTitle in event")
				}
			}
		}
		if !gotTitled {
			t.Error("expected EventTitled event")
		}
	})

	t.Run("truncates long titles", func(t *testing.T) {
		st := newMockStore()
		sess := &domain.Session{ID: "sess-title2", Title: ""}
		st.addSession(sess)

		longMsg := "This is a very long user message that exceeds the fifty character limit for session titles"
		svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
		svc.messages = []domain.TranscriptMessage{
			{Role: "user", Content: longMsg},
		}

		svc.generateAndSetTitle("response", func(evt Event) {})

		if len(sess.Title) > 54 {
			t.Errorf("expected truncated title, got length %d: %q", len(sess.Title), sess.Title)
		}
	})

	t.Run("skips when user renamed", func(t *testing.T) {
		st := newMockStore()
		sess := &domain.Session{ID: "sess-renamed", Title: "My Custom Title"}
		st.addSession(sess)

		svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
		svc.messages = []domain.TranscriptMessage{
			{Role: "user", Content: "Help me refactor"},
			{Role: "assistant", Content: "Sure!"},
		}
		svc.SetUserRenamed()

		var events []Event
		svc.generateAndSetTitle("Sure!", func(evt Event) {
			events = append(events, evt)
		})

		if sess.Title != "My Custom Title" {
			t.Errorf("expected title unchanged after user rename, got %q", sess.Title)
		}
		if len(events) != 0 {
			t.Error("expected no events when user renamed")
		}
	})

	t.Run("skips empty user text", func(t *testing.T) {
		st := newMockStore()
		sess := &domain.Session{ID: "sess-title3", Title: "old"}
		st.addSession(sess)

		svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
		svc.messages = []domain.TranscriptMessage{} // no user messages

		var events []Event
		svc.generateAndSetTitle("response", func(evt Event) {
			events = append(events, evt)
		})

		if sess.Title != "old" {
			t.Errorf("expected title unchanged, got %q", sess.Title)
		}
		if len(events) != 0 {
			t.Error("expected no events for empty user text")
		}
	})
}
