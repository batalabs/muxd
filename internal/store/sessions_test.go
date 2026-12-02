// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"fmt"
	"testing"
)

func TestStore_CreateSession(t *testing.T) {
	s := testStore(t)

	t.Run("creates session with correct fields", func(t *testing.T) {
		sess, err := s.CreateSession("/tmp/project", "claude-sonnet-4-20250514")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if sess.ID == "" {
			t.Error("expected non-empty session ID")
		}
		if sess.ProjectPath != "/tmp/project" {
			t.Errorf("ProjectPath = %q, want %q", sess.ProjectPath, "/tmp/project")
		}
		if sess.Title != "New Session" {
			t.Errorf("Title = %q, want %q", sess.Title, "New Session")
		}
		if sess.Model != "claude-sonnet-4-20250514" {
			t.Errorf("Model = %q, want %q", sess.Model, "claude-sonnet-4-20250514")
		}
	})

	t.Run("creates unique IDs", func(t *testing.T) {
		s1, err := s.CreateSession("/tmp", "m1")
		if err != nil {
			t.Fatalf("CreateSession 1: %v", err)
		}
		s2, err := s.CreateSession("/tmp", "m2")
		if err != nil {
			t.Fatalf("CreateSession 2: %v", err)
		}
		if s1.ID == s2.ID {
			t.Error("expected different session IDs")
		}
	})
}

func TestStore_GetSession(t *testing.T) {
	s := testStore(t)

	t.Run("returns session by ID", func(t *testing.T) {
		created, err := s.CreateSession("/tmp/project", "model-1")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}

		got, err := s.GetSession(created.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.ID != created.ID {
			t.Errorf("ID = %q, want %q", got.ID, created.ID)
		}
		if got.ProjectPath != "/tmp/project" {
			t.Errorf("ProjectPath = %q, want %q", got.ProjectPath, "/tmp/project")
		}
		if got.Model != "model-1" {
			t.Errorf("Model = %q, want %q", got.Model, "model-1")
		}
	})

	t.Run("returns error for nonexistent ID", func(t *testing.T) {
		_, err := s.GetSession("nonexistent-id")
		if err == nil {
			t.Error("expected error for nonexistent session")
		}
	})
}

func TestStore_LatestSession(t *testing.T) {
	s := testStore(t)

	t.Run("returns most recently updated session", func(t *testing.T) {
		s1, err := s.CreateSession("/tmp/project", "m1")
		if err != nil {
			t.Fatalf("CreateSession 1: %v", err)
		}
		s2, err := s.CreateSession("/tmp/project", "m2")
		if err != nil {
			t.Fatalf("CreateSession 2: %v", err)
		}

		// Touch s1 so it becomes the latest.
		if err := s.TouchSession(s1.ID); err != nil {
			t.Fatalf("TouchSession: %v", err)
		}
		_ = s2 // silence unused warning

		latest, err := s.LatestSession("/tmp/project")
		if err != nil {
			t.Fatalf("LatestSession: %v", err)
		}
		if latest.ID != s1.ID {
			t.Errorf("LatestSession ID = %q, want %q", latest.ID, s1.ID)
		}
	})

	t.Run("returns error when no sessions exist", func(t *testing.T) {
		_, err := s.LatestSession("/nonexistent/path")
		if err == nil {
			t.Error("expected error for nonexistent project path")
		}
	})
}

func TestStore_ListSessions(t *testing.T) {
	s := testStore(t)

	t.Run("returns sessions for project path", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			if _, err := s.CreateSession("/tmp/project", "model"); err != nil {
				t.Fatalf("CreateSession %d: %v", i, err)
			}
		}
		// Create one in a different project.
		if _, err := s.CreateSession("/tmp/other", "model"); err != nil {
			t.Fatalf("CreateSession other: %v", err)
		}

		sessions, err := s.ListSessions("/tmp/project", 10)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(sessions) != 3 {
			t.Errorf("got %d sessions, want 3", len(sessions))
		}
	})

	t.Run("respects limit", func(t *testing.T) {
		sessions, err := s.ListSessions("/tmp/project", 2)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(sessions) != 2 {
			t.Errorf("got %d sessions, want 2", len(sessions))
		}
	})

	t.Run("defaults limit to 10 when zero", func(t *testing.T) {
		sessions, err := s.ListSessions("/tmp/project", 0)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(sessions) != 3 {
			t.Errorf("got %d sessions, want 3", len(sessions))
		}
	})

	t.Run("returns empty slice for nonexistent project", func(t *testing.T) {
		sessions, err := s.ListSessions("/nonexistent", 10)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(sessions) != 0 {
			t.Errorf("got %d sessions, want 0", len(sessions))
		}
	})
}

func TestStore_UpdateSessionTitle(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("updates title", func(t *testing.T) {
		if err := s.UpdateSessionTitle(sess.ID, "My New Title"); err != nil {
			t.Fatalf("UpdateSessionTitle: %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Title != "My New Title" {
			t.Errorf("Title = %q, want %q", got.Title, "My New Title")
		}
	})
}

func TestStore_UpdateSessionTokens(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("updates token counts", func(t *testing.T) {
		if err := s.UpdateSessionTokens(sess.ID, 100, 200); err != nil {
			t.Fatalf("UpdateSessionTokens: %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.TotalTokens != 300 {
			t.Errorf("TotalTokens = %d, want 300", got.TotalTokens)
		}
		if got.InputTokens != 100 {
			t.Errorf("InputTokens = %d, want 100", got.InputTokens)
		}
		if got.OutputTokens != 200 {
			t.Errorf("OutputTokens = %d, want 200", got.OutputTokens)
		}
	})
}

func TestStore_UpdateSessionModel(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model-old")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("updates model", func(t *testing.T) {
		if err := s.UpdateSessionModel(sess.ID, "model-new"); err != nil {
			t.Fatalf("UpdateSessionModel: %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.Model != "model-new" {
			t.Errorf("Model = %q, want %q", got.Model, "model-new")
		}
	})
}

func TestStore_TouchSession(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("updates timestamp without error", func(t *testing.T) {
		if err := s.TouchSession(sess.ID); err != nil {
			t.Fatalf("TouchSession: %v", err)
		}
	})
}

func TestStore_SessionTitle(t *testing.T) {
	s := testStore(t)

	t.Run("returns title for existing session", func(t *testing.T) {
		sess, err := s.CreateSession("/tmp", "model")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if err := s.UpdateSessionTitle(sess.ID, "Test Title"); err != nil {
			t.Fatalf("UpdateSessionTitle: %v", err)
		}
		got := s.SessionTitle(sess.ID)
		if got != "Test Title" {
			t.Errorf("SessionTitle = %q, want %q", got, "Test Title")
		}
	})

	t.Run("returns Unknown for nonexistent session", func(t *testing.T) {
		got := s.SessionTitle("nonexistent")
		if got != "Unknown" {
			t.Errorf("SessionTitle = %q, want %q", got, "Unknown")
		}
	})
}

func TestStore_FindSessionByPrefix(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("finds session by ID prefix", func(t *testing.T) {
		prefix := sess.ID[:8]
		got, err := s.FindSessionByPrefix(prefix)
		if err != nil {
			t.Fatalf("FindSessionByPrefix: %v", err)
		}
		if got.ID != sess.ID {
			t.Errorf("ID = %q, want %q", got.ID, sess.ID)
		}
	})

	t.Run("returns error for unmatched prefix", func(t *testing.T) {
		_, err := s.FindSessionByPrefix("zzzzzzzzz")
		if err == nil {
			t.Error("expected error for unmatched prefix")
		}
	})
}

func TestStore_NewFieldDefaults(t *testing.T) {
	s := testStore(t)

	t.Run("new session has empty parent and tags", func(t *testing.T) {
		sess, err := s.CreateSession("/tmp/project", "model")
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.ParentSessionID != "" {
			t.Errorf("ParentSessionID = %q, want empty", got.ParentSessionID)
		}
		if got.BranchPoint != 0 {
			t.Errorf("BranchPoint = %d, want 0", got.BranchPoint)
		}
		if got.Tags != "" {
			t.Errorf("Tags = %q, want empty", got.Tags)
		}
	})
}

func TestStore_DeleteSession(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// Add a message so we can verify cascade.
	if err := s.AppendMessage(sess.ID, "user", "hello", 0); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}

	t.Run("deletes session and cascades messages", func(t *testing.T) {
		if err := s.DeleteSession(sess.ID); err != nil {
			t.Fatalf("DeleteSession: %v", err)
		}
		_, err := s.GetSession(sess.ID)
		if err == nil {
			t.Error("expected error for deleted session")
		}
		msgs, err := s.GetMessages(sess.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 0 {
			t.Errorf("got %d messages, want 0 after cascade delete", len(msgs))
		}
	})
}

func TestStore_BranchSession(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp/project", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// Add 5 messages
	for i := 1; i <= 5; i++ {
		if err := s.AppendMessage(sess.ID, "user", fmt.Sprintf("msg%d", i), 0); err != nil {
			t.Fatalf("AppendMessage %d: %v", i, err)
		}
	}

	t.Run("branches all messages when atSequence is 0", func(t *testing.T) {
		branched, err := s.BranchSession(sess.ID, 0)
		if err != nil {
			t.Fatalf("BranchSession: %v", err)
		}
		if branched.ID == sess.ID {
			t.Error("expected different session ID")
		}
		if branched.ParentSessionID != sess.ID {
			t.Errorf("ParentSessionID = %q, want %q", branched.ParentSessionID, sess.ID)
		}
		if branched.BranchPoint != 5 {
			t.Errorf("BranchPoint = %d, want 5", branched.BranchPoint)
		}
		if branched.MessageCount != 5 {
			t.Errorf("MessageCount = %d, want 5", branched.MessageCount)
		}
		msgs, err := s.GetMessages(branched.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 5 {
			t.Errorf("got %d messages, want 5", len(msgs))
		}
	})

	t.Run("branches at specific sequence", func(t *testing.T) {
		branched, err := s.BranchSession(sess.ID, 3)
		if err != nil {
			t.Fatalf("BranchSession: %v", err)
		}
		if branched.BranchPoint != 3 {
			t.Errorf("BranchPoint = %d, want 3", branched.BranchPoint)
		}
		if branched.MessageCount != 3 {
			t.Errorf("MessageCount = %d, want 3", branched.MessageCount)
		}
		msgs, err := s.GetMessages(branched.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 3 {
			t.Errorf("got %d messages, want 3", len(msgs))
		}
		if msgs[2].Content != "msg3" {
			t.Errorf("last message = %q, want %q", msgs[2].Content, "msg3")
		}
	})

	t.Run("returns error for invalid session", func(t *testing.T) {
		_, err := s.BranchSession("nonexistent", 0)
		if err == nil {
			t.Error("expected error for nonexistent session")
		}
	})

	t.Run("inherits parent fields", func(t *testing.T) {
		if err := s.UpdateSessionTags(sess.ID, "feature,refactor"); err != nil {
			t.Fatalf("UpdateSessionTags: %v", err)
		}
		branched, err := s.BranchSession(sess.ID, 0)
		if err != nil {
			t.Fatalf("BranchSession: %v", err)
		}
		if branched.Tags != "feature,refactor" {
			t.Errorf("Tags = %q, want %q", branched.Tags, "feature,refactor")
		}
		if branched.ProjectPath != "/tmp/project" {
			t.Errorf("ProjectPath = %q, want %q", branched.ProjectPath, "/tmp/project")
		}
	})
}

func TestStore_SessionTitle_defaultTitle(t *testing.T) {
	s := testStore(t)
	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// Before any title update, should return "New Session".
	got := s.SessionTitle(sess.ID)
	if got != "New Session" {
		t.Errorf("SessionTitle = %q, want %q", got, "New Session")
	}
}

func TestStore_ListSessions_negativeLimit(t *testing.T) {
	s := testStore(t)
	if _, err := s.CreateSession("/proj", "model"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// Negative limit should default to 10.
	sessions, err := s.ListSessions("/proj", -1)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Errorf("expected 1 session, got %d", len(sessions))
	}
}
