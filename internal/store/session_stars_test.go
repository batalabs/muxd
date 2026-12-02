// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestStore_UpdateSessionTags(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("sets and retrieves tags", func(t *testing.T) {
		if err := s.UpdateSessionTags(sess.ID, "bugfix,refactor"); err != nil {
			t.Fatalf("UpdateSessionTags: %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Tags != "bugfix,refactor" {
			t.Errorf("Tags = %q, want %q", got.Tags, "bugfix,refactor")
		}
	})

	t.Run("overwrites existing tags", func(t *testing.T) {
		if err := s.UpdateSessionTags(sess.ID, "feature"); err != nil {
			t.Fatalf("UpdateSessionTags: %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Tags != "feature" {
			t.Errorf("Tags = %q, want %q", got.Tags, "feature")
		}
	})

	t.Run("tags appear in ListSessions", func(t *testing.T) {
		sessions, err := s.ListSessions("/tmp", 10)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(sessions) == 0 {
			t.Fatal("expected at least one session")
		}
		if sessions[0].Tags != "feature" {
			t.Errorf("ListSessions Tags = %q, want %q", sessions[0].Tags, "feature")
		}
	})
}

func TestStore_ToggleSessionStar(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("new session is not starred", func(t *testing.T) {
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Starred {
			t.Error("expected Starred = false for new session")
		}
	})

	t.Run("first toggle returns true", func(t *testing.T) {
		newState, err := s.ToggleSessionStar(sess.ID)
		if err != nil {
			t.Fatalf("ToggleSessionStar: %v", err)
		}
		if !newState {
			t.Error("expected ToggleSessionStar to return true after first toggle")
		}
	})

	t.Run("GetSession reflects starred=true after first toggle", func(t *testing.T) {
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if !got.Starred {
			t.Error("expected Starred = true after first toggle")
		}
	})

	t.Run("second toggle returns false", func(t *testing.T) {
		newState, err := s.ToggleSessionStar(sess.ID)
		if err != nil {
			t.Fatalf("ToggleSessionStar: %v", err)
		}
		if newState {
			t.Error("expected ToggleSessionStar to return false after second toggle")
		}
	})

	t.Run("GetSession reflects starred=false after second toggle", func(t *testing.T) {
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Starred {
			t.Error("expected Starred = false after second toggle")
		}
	})
}

func TestStore_SetSessionStar(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("sets starred to true", func(t *testing.T) {
		if err := s.SetSessionStar(sess.ID, true); err != nil {
			t.Fatalf("SetSessionStar(true): %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if !got.Starred {
			t.Error("expected Starred = true")
		}
	})

	t.Run("sets starred to false", func(t *testing.T) {
		if err := s.SetSessionStar(sess.ID, false); err != nil {
			t.Fatalf("SetSessionStar(false): %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Starred {
			t.Error("expected Starred = false")
		}
	})
}

func TestStore_ListStarredSessions(t *testing.T) {
	s := testStore(t)

	s1, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession 1: %v", err)
	}
	s2, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession 2: %v", err)
	}
	s3, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession 3: %v", err)
	}

	// Star s1 and s3, leave s2 unstarred.
	if err := s.SetSessionStar(s1.ID, true); err != nil {
		t.Fatalf("SetSessionStar s1: %v", err)
	}
	if err := s.SetSessionStar(s3.ID, true); err != nil {
		t.Fatalf("SetSessionStar s3: %v", err)
	}
	_ = s2 // s2 intentionally unstarred

	t.Run("returns exactly the starred sessions", func(t *testing.T) {
		sessions, err := s.ListStarredSessions(10)
		if err != nil {
			t.Fatalf("ListStarredSessions: %v", err)
		}
		if len(sessions) != 2 {
			t.Fatalf("got %d sessions, want 2", len(sessions))
		}
		for _, sess := range sessions {
			if !sess.Starred {
				t.Errorf("session %q has Starred = false, want true", sess.ID)
			}
			if sess.ID == s2.ID {
				t.Errorf("unstarred session %q should not be in results", s2.ID)
			}
		}
	})

	t.Run("respects limit", func(t *testing.T) {
		sessions, err := s.ListStarredSessions(1)
		if err != nil {
			t.Fatalf("ListStarredSessions: %v", err)
		}
		if len(sessions) != 1 {
			t.Errorf("got %d sessions, want 1", len(sessions))
		}
	})
}

func TestStore_ToggleSessionStar_missingSession(t *testing.T) {
	s := testStore(t)
	if _, err := s.ToggleSessionStar("missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("ToggleSessionStar(missing) error = %v, want sql.ErrNoRows", err)
	}
}
