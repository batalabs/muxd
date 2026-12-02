// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
)

// newMemoryStore returns a migrated SQLite store backed by an in-memory database.
func newMemoryStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	st, err := store.NewFromDB(db)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// longReplyProvider answers every call with a long text reply, so each
// message is large enough for the token-budget tail to leave a middle to drop.
func longReplyProvider() *funcProvider {
	n := 0
	return &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
		n++
		text := fmt.Sprintf("reply %d %s", n, strings.Repeat("x", 2000))
		return []domain.ContentBlock{{Type: "text", Text: text}}, "end_turn", provider.Usage{InputTokens: 10, OutputTokens: 10}, nil
	}}
}

// forceCompaction runs a Tier 3 compaction on svc with a small tail budget.
func forceCompaction(t *testing.T, svc *Service) {
	t.Helper()
	svc.mu.Lock()
	svc.lastInputTokens = 10_000_000
	svc.tier1Applied = true
	svc.prefs = config.Preferences{Tier1Percent: 0.65, Tier3Percent: 0.85, TailTokenPercent: 0.05}
	svc.runCtx = context.Background()
	before := len(svc.messages)
	svc.mu.Unlock()
	svc.compactIfNeeded(func(Event) {})
	if got := len(svc.Messages()); got >= before {
		t.Fatalf("compaction did not drop messages: %d -> %d", before, got)
	}
}

func submitTurns(svc *Service, n int, label string) {
	for i := 0; i < n; i++ {
		svc.Submit(fmt.Sprintf("%s %d %s", label, i, strings.Repeat("q", 2000)), func(Event) {})
	}
}

// liveTail returns the messages after the latest summary/ack pair, which is
// exactly what Resume must reload from the database.
func liveTail(t *testing.T, msgs []domain.TranscriptMessage) []domain.TranscriptMessage {
	t.Helper()
	for i := len(msgs) - 2; i >= 0; i-- {
		if msgs[i].Role == "user" && strings.Contains(msgs[i].Content, "[Conversation summary]") {
			return msgs[i+2:]
		}
	}
	t.Fatal("no summary message found")
	return nil
}

func sameTranscript(a, b []domain.TranscriptMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].TextContent() != b[i].TextContent() {
			return false
		}
	}
	return true
}

func describe(msgs []domain.TranscriptMessage) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		c := m.TextContent()
		if len(c) > 12 {
			c = c[:12]
		}
		out[i] = m.Role + ":" + c
	}
	return out
}

func TestResume_AfterRepeatedCompaction(t *testing.T) {
	tests := []struct {
		name string
		// seed is persisted before the service starts, then loaded with Resume.
		seed []string
	}{
		{name: "fresh session, two compactions"},
		{name: "first assistant reply is not at index 1", seed: []string{"user", "user", "assistant"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := newMemoryStore(t)
			sess, err := st.CreateSession("/proj", "model")
			if err != nil {
				t.Fatal(err)
			}
			for i, role := range tc.seed {
				if err := st.AppendMessage(sess.ID, role, fmt.Sprintf("seed %d", i), 0); err != nil {
					t.Fatal(err)
				}
			}

			svc := NewService("key", "model", "label", st, sess, longReplyProvider())
			svc.Cwd = t.TempDir()
			if err := svc.Resume(); err != nil {
				t.Fatal(err)
			}

			submitTurns(svc, 15, "first")
			forceCompaction(t, svc)
			submitTurns(svc, 15, "second")
			forceCompaction(t, svc)
			submitTurns(svc, 2, "third")

			want := liveTail(t, svc.Messages())

			resumed := NewService("key", "model", "label", st, sess, longReplyProvider())
			if err := resumed.Resume(); err != nil {
				t.Fatal(err)
			}
			got := resumed.Messages()
			if len(got) < 2 || !strings.Contains(got[0].Content, "[Conversation summary]") {
				t.Fatalf("resumed session does not start with the latest summary: %v", describe(got))
			}
			if !sameTranscript(got[2:], want) {
				t.Fatalf("resumed tail differs from live tail\n got: %v\nwant: %v", describe(got[2:]), describe(want))
			}
		})
	}
}
