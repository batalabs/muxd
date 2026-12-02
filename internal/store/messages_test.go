// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestStore_AppendMessage(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("appends and retrieves plain-text message", func(t *testing.T) {
		if err := s.AppendMessage(sess.ID, "user", "hello", 10); err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}
		if err := s.AppendMessage(sess.ID, "assistant", "hi there", 20); err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}

		msgs, err := s.GetMessages(sess.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 2 {
			t.Fatalf("got %d messages, want 2", len(msgs))
		}
		if msgs[0].Role != "user" || msgs[0].Content != "hello" {
			t.Errorf("msg[0] = {%q, %q}, want {user, hello}", msgs[0].Role, msgs[0].Content)
		}
		if msgs[1].Role != "assistant" || msgs[1].Content != "hi there" {
			t.Errorf("msg[1] = {%q, %q}, want {assistant, hi there}", msgs[1].Role, msgs[1].Content)
		}
	})

	t.Run("updates message count on session", func(t *testing.T) {
		got, err := s.GetSession(sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if got.MessageCount != 2 {
			t.Errorf("MessageCount = %d, want 2", got.MessageCount)
		}
	})
}

func TestStore_AppendMessageBlocks(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("appends and retrieves block-based message", func(t *testing.T) {
		blocks := []domain.ContentBlock{
			{Type: "text", Text: "Here is the result:"},
			{Type: "tool_use", ToolUseID: "tu_1", ToolName: "read_file", ToolInput: map[string]any{"path": "main.go"}},
		}
		if err := s.AppendMessageBlocks(sess.ID, "assistant", blocks, 50); err != nil {
			t.Fatalf("AppendMessageBlocks: %v", err)
		}

		msgs, err := s.GetMessages(sess.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 1 {
			t.Fatalf("got %d messages, want 1", len(msgs))
		}
		msg := msgs[0]
		if msg.Role != "assistant" {
			t.Errorf("Role = %q, want %q", msg.Role, "assistant")
		}
		if len(msg.Blocks) != 2 {
			t.Fatalf("got %d blocks, want 2", len(msg.Blocks))
		}
		if msg.Blocks[0].Type != "text" || msg.Blocks[0].Text != "Here is the result:" {
			t.Errorf("block[0] = %+v, want text block", msg.Blocks[0])
		}
		if msg.Blocks[1].Type != "tool_use" || msg.Blocks[1].ToolName != "read_file" {
			t.Errorf("block[1] = %+v, want tool_use block", msg.Blocks[1])
		}
		// Content should be the concatenation of text blocks.
		if msg.Content != "Here is the result:" {
			t.Errorf("Content = %q, want %q", msg.Content, "Here is the result:")
		}
	})
}

func TestStore_GetMessages_empty(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("returns empty slice for session with no messages", func(t *testing.T) {
		msgs, err := s.GetMessages(sess.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 0 {
			t.Errorf("got %d messages, want 0", len(msgs))
		}
	})
}

func TestStore_MessageSequencing(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("messages are returned in insertion order", func(t *testing.T) {
		for i, text := range []string{"first", "second", "third"} {
			if err := s.AppendMessage(sess.ID, "user", text, i*10); err != nil {
				t.Fatalf("AppendMessage %q: %v", text, err)
			}
		}

		msgs, err := s.GetMessages(sess.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 3 {
			t.Fatalf("got %d messages, want 3", len(msgs))
		}
		for i, want := range []string{"first", "second", "third"} {
			if msgs[i].Content != want {
				t.Errorf("msgs[%d].Content = %q, want %q", i, msgs[i].Content, want)
			}
		}
	})
}

func TestStore_MixedMessages(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("plain and block messages interleave correctly", func(t *testing.T) {
		if err := s.AppendMessage(sess.ID, "user", "hello", 5); err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}
		blocks := []domain.ContentBlock{
			{Type: "text", Text: "response text"},
		}
		if err := s.AppendMessageBlocks(sess.ID, "assistant", blocks, 10); err != nil {
			t.Fatalf("AppendMessageBlocks: %v", err)
		}
		if err := s.AppendMessage(sess.ID, "user", "follow up", 5); err != nil {
			t.Fatalf("AppendMessage: %v", err)
		}

		msgs, err := s.GetMessages(sess.ID)
		if err != nil {
			t.Fatalf("GetMessages: %v", err)
		}
		if len(msgs) != 3 {
			t.Fatalf("got %d messages, want 3", len(msgs))
		}
		if msgs[0].Content != "hello" {
			t.Errorf("msgs[0].Content = %q, want %q", msgs[0].Content, "hello")
		}
		if msgs[1].Content != "response text" {
			t.Errorf("msgs[1].Content = %q, want %q", msgs[1].Content, "response text")
		}
		if !msgs[1].HasBlocks() {
			t.Error("msgs[1] should have blocks")
		}
		if msgs[2].Content != "follow up" {
			t.Errorf("msgs[2].Content = %q, want %q", msgs[2].Content, "follow up")
		}
	})
}

func TestStore_SaveCompaction(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("saves and retrieves compaction", func(t *testing.T) {
		if err := s.SaveCompaction(sess.ID, "summary of old messages", "text", 10); err != nil {
			t.Fatalf("SaveCompaction: %v", err)
		}
		summary, format, cutoff, err := s.LatestCompaction(sess.ID)
		if err != nil {
			t.Fatalf("LatestCompaction: %v", err)
		}
		if summary != "summary of old messages" {
			t.Errorf("summary = %q, want %q", summary, "summary of old messages")
		}
		if format != "text" {
			t.Errorf("format = %q, want text", format)
		}
		if cutoff != 10 {
			t.Errorf("cutoff = %d, want 10", cutoff)
		}
	})

	t.Run("latest compaction wins", func(t *testing.T) {
		if err := s.SaveCompaction(sess.ID, "newer summary", "text", 20); err != nil {
			t.Fatalf("SaveCompaction: %v", err)
		}
		summary, format, cutoff, err := s.LatestCompaction(sess.ID)
		if err != nil {
			t.Fatalf("LatestCompaction: %v", err)
		}
		if summary != "newer summary" {
			t.Errorf("summary = %q, want %q", summary, "newer summary")
		}
		if format != "text" {
			t.Errorf("format = %q, want text", format)
		}
		if cutoff != 20 {
			t.Errorf("cutoff = %d, want 20", cutoff)
		}
	})
}

func TestStore_LatestCompaction_noRecord(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("returns error when no compaction exists", func(t *testing.T) {
		_, _, _, err := s.LatestCompaction(sess.ID)
		if err == nil {
			t.Error("expected error for missing compaction")
		}
	})
}

func TestStore_SaveCompaction_withFormat(t *testing.T) {
	s := testStore(t)
	sess, err := s.CreateSession("/proj", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendMessage(sess.ID, "user", "hello", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCompaction(sess.ID, `{"goal":"test"}`, "json", 1); err != nil {
		t.Fatalf("SaveCompaction: %v", err)
	}
	text, format, cutoff, err := s.LatestCompaction(sess.ID)
	if err != nil {
		t.Fatalf("LatestCompaction: %v", err)
	}
	if text != `{"goal":"test"}` {
		t.Errorf("summary_text = %q, want json object", text)
	}
	if format != "json" {
		t.Errorf("summary_format = %q, want json", format)
	}
	if cutoff != 1 {
		t.Errorf("cutoff_sequence = %d, want 1", cutoff)
	}
}

func TestStore_LatestCompaction_legacyTextFormat(t *testing.T) {
	s := testStore(t)
	sess, err := s.CreateSession("/proj", "claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	// Insert a legacy record without summary_format (simulates old DB).
	_, err = s.db.Exec(
		`INSERT INTO compactions (id, session_id, summary_text, cutoff_sequence) VALUES (?, ?, ?, ?)`,
		domain.NewUUID(), sess.ID, "old prose summary", 5)
	if err != nil {
		t.Fatal(err)
	}
	_, format, _, err := s.LatestCompaction(sess.ID)
	if err != nil {
		t.Fatalf("LatestCompaction: %v", err)
	}
	if format != "text" {
		t.Errorf("legacy format = %q, want text", format)
	}
}

func TestStore_GetMessagesAfterSequence(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Add 5 messages (sequences 1-5)
	for i := 1; i <= 5; i++ {
		if err := s.AppendMessage(sess.ID, "user", fmt.Sprintf("msg%d", i), 0); err != nil {
			t.Fatalf("AppendMessage %d: %v", i, err)
		}
	}

	t.Run("returns messages after sequence", func(t *testing.T) {
		msgs, err := s.GetMessagesAfterSequence(sess.ID, 3)
		if err != nil {
			t.Fatalf("GetMessagesAfterSequence: %v", err)
		}
		if len(msgs) != 2 {
			t.Fatalf("got %d messages, want 2", len(msgs))
		}
		if msgs[0].Content != "msg4" {
			t.Errorf("msgs[0].Content = %q, want %q", msgs[0].Content, "msg4")
		}
		if msgs[1].Content != "msg5" {
			t.Errorf("msgs[1].Content = %q, want %q", msgs[1].Content, "msg5")
		}
	})

	t.Run("returns all messages when afterSequence is 0", func(t *testing.T) {
		msgs, err := s.GetMessagesAfterSequence(sess.ID, 0)
		if err != nil {
			t.Fatalf("GetMessagesAfterSequence: %v", err)
		}
		if len(msgs) != 5 {
			t.Errorf("got %d messages, want 5", len(msgs))
		}
	})
}

func TestStore_MessageMaxSequence(t *testing.T) {
	s := testStore(t)

	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	t.Run("returns 0 for session with no messages", func(t *testing.T) {
		seq, err := s.MessageMaxSequence(sess.ID)
		if err != nil {
			t.Fatalf("MessageMaxSequence: %v", err)
		}
		if seq != 0 {
			t.Errorf("seq = %d, want 0", seq)
		}
	})

	t.Run("returns correct max after appending messages", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			if err := s.AppendMessage(sess.ID, "user", "msg", 0); err != nil {
				t.Fatalf("AppendMessage: %v", err)
			}
		}
		seq, err := s.MessageMaxSequence(sess.ID)
		if err != nil {
			t.Fatalf("MessageMaxSequence: %v", err)
		}
		if seq != 3 {
			t.Errorf("seq = %d, want 3", seq)
		}
	})
}

func TestStore_GetMessagesAfterSequence_withBlocks(t *testing.T) {
	s := testStore(t)
	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Append plain text first.
	if err := s.AppendMessage(sess.ID, "user", "hello", 0); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	// Append block message at sequence 2.
	blocks := []domain.ContentBlock{
		{Type: "text", Text: "response"},
		{Type: "tool_use", ToolUseID: "t1", ToolName: "bash"},
	}
	if err := s.AppendMessageBlocks(sess.ID, "assistant", blocks, 0); err != nil {
		t.Fatalf("AppendMessageBlocks: %v", err)
	}

	msgs, err := s.GetMessagesAfterSequence(sess.ID, 1)
	if err != nil {
		t.Fatalf("GetMessagesAfterSequence: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if !msgs[0].HasBlocks() {
		t.Error("expected blocks to be populated")
	}
	if len(msgs[0].Blocks) != 2 {
		t.Errorf("expected 2 blocks, got %d", len(msgs[0].Blocks))
	}
	if msgs[0].Content != "response" {
		t.Errorf("Content = %q, want %q", msgs[0].Content, "response")
	}
}

func TestStore_AppendMessage_concurrentSequences(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "muxd.db")+"?_pragma=journal_mode(wal)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	s, err := NewFromDB(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	sess, err := s.CreateSession("/tmp", "model")
	if err != nil {
		t.Fatal(err)
	}

	const writers, perWriter = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers*perWriter)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				if w%2 == 0 {
					errs <- s.AppendMessage(sess.ID, "user", "text", 1)
				} else {
					errs <- s.AppendMessageBlocks(sess.ID, "assistant", []domain.ContentBlock{{Type: "text", Text: "x"}}, 1)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	var total, distinct int
	if err := db.QueryRow("SELECT COUNT(*), COUNT(DISTINCT sequence) FROM messages WHERE session_id = ?", sess.ID).Scan(&total, &distinct); err != nil {
		t.Fatal(err)
	}
	if total != writers*perWriter || distinct != total {
		t.Errorf("got %d messages with %d distinct sequences, want %d unique", total, distinct, writers*perWriter)
	}
	got, err := s.GetSession(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageCount != writers*perWriter {
		t.Errorf("MessageCount = %d, want %d", got.MessageCount, writers*perWriter)
	}
}
