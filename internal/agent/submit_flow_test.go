// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// scriptedProvider returns one scripted response per call and records the
// history each call received. Calls past the script end the turn.
type scriptedResponse struct {
	blocks []domain.ContentBlock
	stop   string
	usage  provider.Usage
	err    error
}

func scriptedProvider(seen *[][]domain.TranscriptMessage, script ...scriptedResponse) *funcProvider {
	call := 0
	return &funcProvider{stream: func(_ context.Context, msgs []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
		if seen != nil {
			*seen = append(*seen, append([]domain.TranscriptMessage(nil), msgs...))
		}
		if call >= len(script) {
			return []domain.ContentBlock{{Type: "text", Text: "end"}}, "end_turn", provider.Usage{}, nil
		}
		r := script[call]
		call++
		return r.blocks, r.stop, r.usage, r.err
	}}
}

func eventKinds(events []Event) []EventKind {
	kinds := make([]EventKind, len(events))
	for i, e := range events {
		kinds[i] = e.Kind
	}
	return kinds
}

func TestSubmit_ToolTurnEventsAndPersistence(t *testing.T) {
	st := newMockStore()
	sess, _ := st.CreateSession("/p", "m")
	prov := scriptedProvider(nil,
		scriptedResponse{blocks: []domain.ContentBlock{{Type: "tool_use", ToolUseID: "t1", ToolName: "todo_read", ToolInput: map[string]any{}}}, stop: "tool_use", usage: provider.Usage{InputTokens: 3, OutputTokens: 4}},
		scriptedResponse{blocks: []domain.ContentBlock{{Type: "text", Text: "all done"}}, stop: "end_turn", usage: provider.Usage{InputTokens: 5, OutputTokens: 6}},
	)
	svc := NewService("k", "m", "m", st, sess, prov)
	svc.titled = true
	svc.Cwd = t.TempDir()

	var events []Event
	svc.Submit("do it", func(e Event) { events = append(events, e) })

	want := []EventKind{EventStreamDone, EventToolStart, EventToolDone, EventStreamDone, EventTurnDone}
	if got := eventKinds(events); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if events[0].StopReason != "tool_use" || events[3].StopReason != "end_turn" || events[4].StopReason != "end_turn" {
		t.Errorf("stop reasons = %q, %q, %q", events[0].StopReason, events[3].StopReason, events[4].StopReason)
	}

	msgs := svc.Messages()
	wantRoles := []string{"user", "assistant", "user", "assistant"}
	if len(msgs) != len(wantRoles) {
		t.Fatalf("messages = %d, want %d", len(msgs), len(wantRoles))
	}
	for i, m := range msgs {
		if m.Role != wantRoles[i] || m.Seq != i+1 {
			t.Errorf("message %d = %s seq %d, want %s seq %d", i, m.Role, m.Seq, wantRoles[i], i+1)
		}
	}
	if msgs[2].Blocks[0].Type != "tool_result" || msgs[2].Blocks[0].ToolUseID != "t1" {
		t.Errorf("tool result message = %+v", msgs[2])
	}
	stored, _ := st.GetMessages(sess.ID)
	if len(stored) != 4 {
		t.Errorf("stored messages = %d, want 4", len(stored))
	}
	if in, out := svc.inputTokens, svc.outputTokens; in != 8 || out != 10 {
		t.Errorf("session tokens = %d/%d, want 8/10", in, out)
	}
	if st.sessions[sess.ID].InputTokens != 8 {
		t.Errorf("stored session input tokens = %d, want 8", st.sessions[sess.ID].InputTokens)
	}
}

func TestSubmitBlocks_PersistsBlocksWithTextContent(t *testing.T) {
	st := newMockStore()
	sess, _ := st.CreateSession("/p", "m")
	svc := NewService("k", "m", "m", st, sess, scriptedProvider(nil))
	svc.titled = true

	svc.SubmitBlocks([]domain.ContentBlock{
		{Type: "image", MediaType: "image/png", Base64Data: "AAAA"},
		{Type: "text", Text: "what is this"},
	}, func(Event) {})

	msgs := svc.Messages()
	if len(msgs) != 2 || len(msgs[0].Blocks) != 2 || msgs[0].Content != "what is this" || msgs[0].Seq != 1 {
		t.Fatalf("first message = %+v", msgs[0])
	}
	stored, _ := st.GetMessages(sess.ID)
	if len(stored[0].Blocks) != 2 {
		t.Errorf("stored user message lost its blocks: %+v", stored[0])
	}
}

func TestSubmit_ImageErrorStripsImagesAndPersistsError(t *testing.T) {
	st := newMockStore()
	sess, _ := st.CreateSession("/p", "m")
	prov := scriptedProvider(nil, scriptedResponse{err: errors.New("This model may not support images")})
	svc := NewService("k", "m", "m", st, sess, prov)

	var events []Event
	svc.SubmitBlocks([]domain.ContentBlock{
		{Type: "image", MediaType: "image/png", Base64Data: "AAAA"},
	}, func(e Event) { events = append(events, e) })

	if got := eventKinds(events); !reflect.DeepEqual(got, []EventKind{EventError}) {
		t.Fatalf("events = %v, want a single error", got)
	}
	msgs := svc.Messages()
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want user + error", len(msgs))
	}
	if len(msgs[0].Blocks) != 0 || !strings.Contains(msgs[0].Content, "image removed") {
		t.Errorf("image was not stripped: %+v", msgs[0])
	}
	if msgs[1].Role != "assistant" || !strings.HasPrefix(msgs[1].Content, "Error: ") || msgs[1].Seq != 2 {
		t.Errorf("error message = %+v", msgs[1])
	}
}

func TestSubmit_ContextWindowExceededForcesCompaction(t *testing.T) {
	prov := scriptedProvider(nil, scriptedResponse{blocks: []domain.ContentBlock{{Type: "text", Text: "x"}}, stop: "model_context_window_exceeded"})
	svc := &Service{apiKey: "k", modelID: "unknown-model", prov: prov, lastInputTokens: 42}
	svc.Submit("hi", func(Event) {})
	if svc.lastInputTokens != defaultContextWindow {
		t.Errorf("lastInputTokens = %d, want %d", svc.lastInputTokens, defaultContextWindow)
	}
}

func TestSubmit_MaxIterationsCapsLoop(t *testing.T) {
	toolTurn := scriptedResponse{blocks: []domain.ContentBlock{{Type: "tool_use", ToolUseID: "t", ToolName: "todo_read", ToolInput: map[string]any{}}}, stop: "tool_use"}
	svc := &Service{apiKey: "k", modelID: "m", prov: scriptedProvider(nil, toolTurn, toolTurn, toolTurn, toolTurn)}
	svc.SetMaxIterations(2)
	svc.Cwd = t.TempDir()

	var gotErr error
	svc.Submit("hi", func(e Event) {
		if e.Kind == EventError {
			gotErr = e.Err
		}
	})
	if gotErr == nil || !strings.Contains(gotErr.Error(), "3 iterations, limit: 2") {
		t.Fatalf("err = %v, want the iteration limit", gotErr)
	}
}

func TestSubmit_RepairsDanglingToolUseBeforeCalling(t *testing.T) {
	var seen [][]domain.TranscriptMessage
	svc := &Service{apiKey: "k", modelID: "m", prov: scriptedProvider(&seen), titled: true}
	svc.messages = []domain.TranscriptMessage{
		{Role: "user", Content: "first"},
		{Role: "assistant", Blocks: []domain.ContentBlock{{Type: "tool_use", ToolUseID: "lost", ToolName: "bash"}}},
	}
	svc.Submit("next", func(Event) {})

	for _, m := range seen[0] {
		for _, b := range m.Blocks {
			if b.Type == "tool_use" {
				t.Fatalf("provider received a dangling tool_use: %+v", seen[0])
			}
		}
	}
	for _, m := range svc.Messages() {
		for _, b := range m.Blocks {
			if b.ToolUseID == "lost" {
				t.Fatalf("history still holds the dangling tool_use")
			}
		}
	}
}

func TestSubmit_ServerCompactionBlockEmitsCompacted(t *testing.T) {
	prov := scriptedProvider(nil, scriptedResponse{blocks: []domain.ContentBlock{{Type: "compaction", Text: "sum"}, {Type: "text", Text: "ok"}}, stop: "end_turn"})
	svc := &Service{apiKey: "k", modelID: "m", prov: prov, titled: true}
	var events []Event
	svc.Submit("hi", func(e Event) { events = append(events, e) })
	want := []EventKind{EventCompacted, EventStreamDone, EventTurnDone}
	if got := eventKinds(events); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestStripImageBlocks(t *testing.T) {
	tests := []struct {
		name string
		in   domain.TranscriptMessage
		want domain.TranscriptMessage
	}{
		{"plain text kept", domain.TranscriptMessage{Role: "user", Content: "hi", Seq: 3}, domain.TranscriptMessage{Role: "user", Content: "hi", Seq: 3}},
		{"image dropped, text kept",
			domain.TranscriptMessage{Role: "user", Content: "look", Blocks: []domain.ContentBlock{{Type: "image"}, {Type: "text", Text: "look"}}, Seq: 4},
			domain.TranscriptMessage{Role: "user", Content: "look", Blocks: []domain.ContentBlock{{Type: "text", Text: "look"}}, Seq: 4}},
		{"image only becomes a note",
			domain.TranscriptMessage{Role: "user", Blocks: []domain.ContentBlock{{Type: "image"}}},
			domain.TranscriptMessage{Role: "user", Content: "[image removed — not supported by this model]"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := stripImageBlocks([]domain.TranscriptMessage{tc.in})
			if !reflect.DeepEqual(got[0], tc.want) {
				t.Errorf("got %+v, want %+v", got[0], tc.want)
			}
		})
	}
}
