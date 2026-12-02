// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

// ---------------------------------------------------------------------------
// TestCompactSummaryPrompt
// ---------------------------------------------------------------------------

func TestCompactSummaryPrompt(t *testing.T) {
	requiredSections := []string{
		"## Decisions made",
		"## Files changed",
		"## Current plan",
		"## Key constraints",
		"## Errors encountered",
	}
	for _, section := range requiredSections {
		t.Run("contains "+section, func(t *testing.T) {
			if !strings.Contains(compactSummaryPrompt, section) {
				t.Errorf("compactSummaryPrompt missing required section %q", section)
			}
		})
	}
}

func TestPersistCompaction(t *testing.T) {
	t.Run("skips when no store", func(t *testing.T) {
		svc := &Service{session: &domain.Session{ID: "s1"}}
		// Should not panic
		svc.persistCompaction("summary", seqMessages(3, 10), seqMessages(13, 2))
	})

	t.Run("skips when no session", func(t *testing.T) {
		svc := &Service{store: newMockStore()}
		// Should not panic
		svc.persistCompaction("summary", seqMessages(3, 10), seqMessages(13, 2))
	})

	t.Run("saves compaction to store", func(t *testing.T) {
		st := &persistCompactionMock{
			mockStore: newMockStore(),
		}
		sess := &domain.Session{ID: "sess-persist"}
		st.addSession(sess)

		svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
		svc.persistCompaction("test summary", seqMessages(3, 28), seqMessages(31, 4))

		if !st.savedCalled {
			t.Error("expected SaveCompaction to be called")
		}
		if st.savedSummary != "test summary" {
			t.Errorf("expected saved summary 'test summary', got %q", st.savedSummary)
		}
		// The tail starts at sequence 31, so the cutoff is 30.
		if st.savedCutoff != 30 {
			t.Errorf("expected cutoff 30, got %d", st.savedCutoff)
		}
	})

	t.Run("skips when droppedCount is zero", func(t *testing.T) {
		st := &persistCompactionMock{
			mockStore: newMockStore(),
		}
		sess := &domain.Session{ID: "sess-empty"}
		st.addSession(sess)

		svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
		svc.persistCompaction("summary", nil, seqMessages(3, 4))

		if st.savedCalled {
			t.Error("SaveCompaction should not be called when nothing was dropped")
		}
	})
}

func TestCompactMessages_edgeCases(t *testing.T) {
	t.Run("tailStart equals headEnd returns no compaction", func(t *testing.T) {
		// Exactly 20+2 messages (boundary)
		var msgs []domain.TranscriptMessage
		msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: "q"})
		msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: "a"})
		for i := 0; i < 20; i++ {
			if i%2 == 0 {
				msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: "q"})
			} else {
				msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: "a"})
			}
		}
		result := CompactMessages(msgs)
		if result.DidCompact {
			t.Error("expected no compaction at exact boundary")
		}
	})

	t.Run("no assistant in head", func(t *testing.T) {
		// All user messages -headEnd should be 1
		var msgs []domain.TranscriptMessage
		for i := 0; i < 20+5; i++ {
			if i%2 == 0 {
				msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: "q"})
			} else {
				msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: "a"})
			}
		}
		// Remove the first assistant to test the headEnd=1 branch
		msgs[1] = domain.TranscriptMessage{Role: "user", Content: "also user"}

		result := CompactMessages(msgs)
		// Should still produce valid output
		if result.DidCompact && len(result.Messages) == 0 {
			t.Error("compaction produced empty messages")
		}
	})
}

// ---------------------------------------------------------------------------
// TestCompactMessagesWithTailStart
// ---------------------------------------------------------------------------

func TestCompactMessagesWithTailStart(t *testing.T) {
	// Build a conversation: 1 user + 1 assistant (head), then 6 user/assistant pairs (middle), then 2 messages tail.
	makeMsg := func(role, content string) domain.TranscriptMessage {
		return domain.TranscriptMessage{Role: role, Content: content}
	}
	msgs := []domain.TranscriptMessage{
		makeMsg("user", "msg0"),
		makeMsg("assistant", "msg1"),
		makeMsg("user", "msg2"),
		makeMsg("assistant", "msg3"),
		makeMsg("user", "msg4"),
		makeMsg("assistant", "msg5"),
		makeMsg("user", "msg6"),
		makeMsg("assistant", "msg7"),
	}

	cases := []struct {
		name        string
		tailStart   int
		wantCompact bool
	}{
		{
			name:        "tailStart 0 means budget covers all — no compaction",
			tailStart:   0,
			wantCompact: false,
		},
		{
			name:        "tailStart at or before headEnd — no compaction",
			tailStart:   1, // headEnd is 2 (after first assistant), 1 < 2 triggers guard
			wantCompact: false,
		},
		{
			name:        "valid tailStart produces compaction",
			tailStart:   4,
			wantCompact: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := compactMessagesWithTailStart(msgs, tc.tailStart)
			if result.DidCompact != tc.wantCompact {
				t.Errorf("DidCompact = %v, want %v (tailStart=%d)", result.DidCompact, tc.wantCompact, tc.tailStart)
			}
			if tc.wantCompact {
				// Verify the tail starts on a user message
				tailMsg := result.Messages[len(result.Messages)-len(msgs[tc.tailStart:])]
				if tailMsg.Role != "user" {
					t.Errorf("tail start role = %q, want %q", tailMsg.Role, "user")
				}
				// Dropped messages should be non-empty
				if len(result.Dropped) == 0 {
					t.Error("expected Dropped to be non-empty when compacted")
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type persistCompactionMock struct {
	*mockStore
	savedCalled  bool
	savedSummary string
	savedFormat  string
	savedCutoff  int
}

func (s *persistCompactionMock) SaveCompaction(sessionID, summaryText, summaryFormat string, cutoffSequence int) error {
	s.savedCalled = true
	s.savedSummary = summaryText
	s.savedFormat = summaryFormat
	s.savedCutoff = cutoffSequence
	return nil
}

func (s *persistCompactionMock) MessageMaxSequence(sessionID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages[sessionID]), nil
}

// ---------------------------------------------------------------------------
// TestPersistCompaction_CutoffMatchesActualDroppedRange
// ---------------------------------------------------------------------------

// compactionTrackingStore captures the cutoff persisted by SaveCompaction.
type compactionTrackingStore struct {
	*mockStore
	persistedCutoff int
}

func (s *compactionTrackingStore) SaveCompaction(sessionID, summary, format string, cutoff int) error {
	s.persistedCutoff = cutoff
	return nil
}

func TestPersistCompaction_CutoffMatchesActualDroppedRange(t *testing.T) {
	store := &compactionTrackingStore{mockStore: newMockStore()}
	sess, _ := store.CreateSession("/cwd", "stub")
	// Insert 50 messages — sequences 1..50.
	for i := 0; i < 50; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		_ = store.AppendMessage(sess.ID, role, "msg", 0)
	}

	svc := &Service{
		store:   store,
		session: sess,
		Cwd:     "/cwd",
	}

	// Simulate having dropped 30 messages (head=2, dropped=30, tail=18).
	// The tail starts at sequence 33, so the cutoff is 32.
	svc.persistCompaction("summary text", seqMessages(3, 30), seqMessages(33, 18))

	if store.persistedCutoff != 32 {
		t.Fatalf("cutoff = %d, want 32 (head=2 + dropped=30)", store.persistedCutoff)
	}
}

// seqMessages returns n alternating user/assistant messages whose store
// sequences start at first.
func seqMessages(first, n int) []domain.TranscriptMessage {
	msgs := make([]domain.TranscriptMessage, n)
	for i := range msgs {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs[i] = domain.TranscriptMessage{Role: role, Content: "msg", Seq: first + i}
	}
	return msgs
}

func TestCompactionCutoff(t *testing.T) {
	synthetic := []domain.TranscriptMessage{{Role: "user", Content: "[summary]"}, {Role: "assistant", Content: "ok"}}
	tests := []struct {
		name          string
		dropped, tail []domain.TranscriptMessage
		want          int
	}{
		{"tail start decides", seqMessages(3, 4), seqMessages(7, 2), 6},
		{"synthetic messages in dropped range are ignored", append(synthetic, seqMessages(9, 6)...), seqMessages(15, 4), 14},
		{"unpersisted tail falls back to last dropped sequence", seqMessages(3, 4), synthetic, 6},
		{"unpersisted tail head is skipped", seqMessages(3, 4), append(synthetic[:1:1], seqMessages(8, 2)...), 7},
		{"nothing persisted", synthetic, synthetic, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := compactionCutoff(tc.dropped, tc.tail); got != tc.want {
				t.Errorf("compactionCutoff = %d, want %d", got, tc.want)
			}
		})
	}
}

// fakeProvider is defined in session_test.go -the compiler sees it package-wide.
// We need a provider for summarizationModel tests.
var _ provider.Provider = (*fakeProvider)(nil)

// ---------------------------------------------------------------------------
// TestPersistCompaction_writesContextKeys
// ---------------------------------------------------------------------------

func TestPersistCompaction_writesContextKeys(t *testing.T) {
	dir := t.TempDir()

	doc := ContextDoc{
		Goal:        "test goal",
		ActiveFiles: []ActiveFile{{Path: "main.go"}},
		Decisions:   []string{"decision 1"},
	}
	docPath := contextDocPath(dir, "sess-1")
	if err := saveContextDoc(docPath, doc); err != nil {
		t.Fatalf("saveContextDoc: %v", err)
	}

	// Call WriteContextKeys directly to verify it works with a ContextDoc's data.
	filePaths := make([]string, len(doc.ActiveFiles))
	for i, f := range doc.ActiveFiles {
		filePaths[i] = f.Path
	}
	err := tools.WriteContextKeys(dir, "sess-1", doc.Goal, filePaths, doc.Decisions)
	if err != nil {
		t.Fatalf("WriteContextKeys: %v", err)
	}

	val, err := tools.GetMemory(dir, "muxd:context:goal")
	if err != nil {
		t.Fatalf("GetMemory: %v", err)
	}
	if val != "test goal" {
		t.Errorf("goal = %q, want %q", val, "test goal")
	}

	files, err := tools.GetMemory(dir, "muxd:context:files")
	if err != nil {
		t.Fatalf("GetMemory files: %v", err)
	}
	if files != "main.go" {
		t.Errorf("files = %q, want %q", files, "main.go")
	}

	decisions, err := tools.GetMemory(dir, "muxd:context:decisions")
	if err != nil {
		t.Fatalf("GetMemory decisions: %v", err)
	}
	if decisions != "decision 1" {
		t.Errorf("decisions = %q, want %q", decisions, "decision 1")
	}
}

func TestCompactMessages(t *testing.T) {
	t.Run("does not compact short conversations", func(t *testing.T) {
		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "hi"},
		}
		result := CompactMessages(msgs)
		if result.DidCompact {
			t.Error("expected DidCompact=false for short conversation")
		}
		if len(result.Messages) != 2 {
			t.Errorf("expected 2 messages, got %d", len(result.Messages))
		}
		if result.Dropped != nil {
			t.Errorf("expected nil Dropped, got %d messages", len(result.Dropped))
		}
	})

	t.Run("compacts long conversations", func(t *testing.T) {
		// Create a conversation long enough to exceed the compaction tail window
		var msgs []domain.TranscriptMessage
		msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: "first question"})
		msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: "first answer"})
		for i := 0; i < 30; i++ {
			if i%2 == 0 {
				msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("q%d", i)})
			} else {
				msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("a%d", i)})
			}
		}

		result := CompactMessages(msgs)
		if !result.DidCompact {
			t.Error("expected DidCompact=true for long conversation")
		}
		if len(result.Messages) >= len(msgs) {
			t.Errorf("expected compacted length < %d, got %d", len(msgs), len(result.Messages))
		}
		// Should start with the first user message
		if result.Messages[0].Role != "user" || result.Messages[0].Content != "first question" {
			t.Errorf("expected first message preserved, got %s %q", result.Messages[0].Role, result.Messages[0].Content)
		}
		// Should contain compaction notice
		found := false
		for _, m := range result.Messages {
			if strings.Contains(m.Content, "compacted") {
				found = true
				break
			}
		}
		if !found {
			t.Error("expected compaction notice in result")
		}
		// Dropped messages should be non-empty
		if len(result.Dropped) == 0 {
			t.Error("expected non-empty Dropped slice")
		}
		// Verify dropped messages don't include head or tail
		if result.Dropped[0].Content == "first question" {
			t.Error("Dropped should not include the head message")
		}
	})
}

func TestCompactMessages_FoldsEarlierSummaryIntoTheNextOne(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: previousSummaryHeading + "\n\nEarlier work: fixed the login bug."},
		{Role: "assistant", Content: "Understood. I'll continue with the context available."},
	}
	for i := 0; i < 30; i++ {
		msgs = append(msgs,
			domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("question %d", i)},
			domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("answer %d", i)},
		)
	}
	result := CompactMessages(msgs)
	if !result.DidCompact {
		t.Fatal("expected compaction")
	}
	if !isCompactionSummary(result.Dropped[0]) {
		t.Fatalf("the earlier summary was kept instead of being summarized again; first dropped = %q", result.Dropped[0].Content)
	}
	for _, m := range result.Messages[:2] {
		if strings.Contains(m.Content, "Earlier work") {
			t.Fatal("the earlier summary is still kept verbatim at the head")
		}
	}
	if !strings.Contains(serializeMessagesForSummary(result.Dropped), "fixed the login bug") {
		t.Fatal("the earlier summary's content does not reach the new summary")
	}
}

func TestIsCompactionSummary(t *testing.T) {
	tests := []struct {
		msg  domain.TranscriptMessage
		want bool
	}{
		{domain.TranscriptMessage{Role: "user", Content: previousSummaryHeading + "\n\nx"}, true},
		{domain.TranscriptMessage{Role: "user", Content: "[12 earlier messages compacted to save context]"}, true},
		{domain.TranscriptMessage{Role: "user", Content: "[3 earlier messages were compacted. No summary available.]"}, true},
		{domain.TranscriptMessage{Role: "user", Content: "[x] please fix the checkbox list"}, false},
		{domain.TranscriptMessage{Role: "assistant", Content: previousSummaryHeading}, false},
	}
	for _, tt := range tests {
		if got := isCompactionSummary(tt.msg); got != tt.want {
			t.Errorf("isCompactionSummary(%q) = %v, want %v", tt.msg.Content, got, tt.want)
		}
	}
}
