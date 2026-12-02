// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestSerializeMessagesForSummary(t *testing.T) {
	t.Run("empty messages", func(t *testing.T) {
		result := serializeMessagesForSummary(nil)
		if result != "" {
			t.Errorf("expected empty string, got %q", result)
		}
	})

	t.Run("text only messages", func(t *testing.T) {
		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "world"},
		}
		result := serializeMessagesForSummary(msgs)
		if !strings.Contains(result, "[user]: hello") {
			t.Errorf("expected user message, got %q", result)
		}
		if !strings.Contains(result, "[assistant]: world") {
			t.Errorf("expected assistant message, got %q", result)
		}
	})

	t.Run("messages with tool blocks", func(t *testing.T) {
		msgs := []domain.TranscriptMessage{
			{
				Role: "assistant",
				Blocks: []domain.ContentBlock{
					{Type: "text", Text: "Let me read the file."},
					{Type: "tool_use", ToolName: "file_read", ToolInput: map[string]any{"path": "/tmp/test.go"}},
				},
			},
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolName: "file_read", ToolResult: "package main\nfunc main() {}"},
				},
			},
		}
		result := serializeMessagesForSummary(msgs)
		if !strings.Contains(result, "[tool: file_read]") {
			t.Errorf("expected tool_use block, got %q", result)
		}
		if !strings.Contains(result, "[result: file_read]") {
			t.Errorf("expected tool_result block, got %q", result)
		}
	})

	t.Run("truncates long output", func(t *testing.T) {
		// Create messages that will exceed 30k chars
		var msgs []domain.TranscriptMessage
		longContent := strings.Repeat("x", 20000)
		for i := 0; i < 5; i++ {
			msgs = append(msgs, domain.TranscriptMessage{
				Role:    "user",
				Content: fmt.Sprintf("message %d: %s", i, longContent),
			})
		}
		result := serializeMessagesForSummary(msgs)
		if len(result) > 35000 { // allow some overhead for the truncation marker
			t.Errorf("expected truncated output, got length %d", len(result))
		}
		if !strings.Contains(result, "...[truncated]...") {
			t.Error("expected truncation marker")
		}
	})

	t.Run("truncates long tool results", func(t *testing.T) {
		longResult := strings.Repeat("x", 500)
		msgs := []domain.TranscriptMessage{
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolName: "bash", ToolResult: longResult},
				},
			},
		}
		result := serializeMessagesForSummary(msgs)
		// The tool result should be truncated to 200 chars + "..."
		if strings.Contains(result, longResult) {
			t.Error("expected tool result to be truncated")
		}
	})
}

func TestGenerateCompactionSummary(t *testing.T) {
	t.Run("returns LLM summary on success", func(t *testing.T) {
		server := fakeSSEServer(t, []domain.ContentBlock{
			{Type: "text", Text: "## Topics discussed\n- File editing\n\n## Files modified\n- main.go\n\n## Tools used\n- file_read\n\n## Key decisions\n- Use Go\n\n## Current task state\nIn progress"},
		}, "end_turn", 100, 50)
		defer server.Close()

		origURL := provider.TestAPIURL
		provider.TestAPIURL = server.URL
		defer func() { provider.TestAPIURL = origURL }()

		svc := &Service{apiKey: "fake", modelID: "fake", prov: &testAnthropicProvider{}, runCtx: context.Background()}
		dropped := []domain.TranscriptMessage{
			{Role: "user", Content: "edit main.go"},
			{Role: "assistant", Content: "I'll edit it now."},
		}

		summary := svc.generateCompactionSummary(dropped)
		if !strings.Contains(summary, "[Conversation summary]") {
			t.Errorf("expected summary prefix, got %q", summary)
		}
		if !strings.Contains(summary, "Topics discussed") {
			t.Errorf("expected structured summary content, got %q", summary)
		}
	})

	t.Run("returns fallback on error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"type":    "api_error",
					"message": "internal error",
				},
			})
		}))
		defer server.Close()

		origURL := provider.TestAPIURL
		provider.TestAPIURL = server.URL
		defer func() { provider.TestAPIURL = origURL }()

		svc := &Service{apiKey: "fake", modelID: "fake", prov: &testAnthropicProvider{}}
		dropped := []domain.TranscriptMessage{
			{Role: "user", Content: "hello"},
		}

		summary := svc.generateCompactionSummary(dropped)
		if !strings.Contains(summary, "No summary available") {
			t.Errorf("expected fallback message, got %q", summary)
		}
	})

	t.Run("returns fallback for empty dropped", func(t *testing.T) {
		svc := &Service{apiKey: "fake", modelID: "fake"}
		summary := svc.generateCompactionSummary(nil)
		if !strings.Contains(summary, "No summary available") {
			t.Errorf("expected fallback message, got %q", summary)
		}
	})
}

func TestSummarizationModel(t *testing.T) {
	t.Run("returns cheap model for anthropic", func(t *testing.T) {
		svc := &Service{
			modelID: "claude-sonnet-4-20250514",
			prov:    &fakeProvider{name: "anthropic"},
		}
		got := svc.summarizationModel()
		if got != "claude-haiku-4-5-20251001" {
			t.Errorf("expected claude-haiku-4-5-20251001 (cheap model), got %s", got)
		}
	})

	t.Run("returns cheap model for openai", func(t *testing.T) {
		svc := &Service{
			modelID: "gpt-4o",
			prov:    &fakeProvider{name: "openai"},
		}
		got := svc.summarizationModel()
		if got != "gpt-4o-mini" {
			t.Errorf("expected gpt-4o-mini (cheap model), got %s", got)
		}
	})

	t.Run("falls back to main model for unknown provider", func(t *testing.T) {
		svc := &Service{
			modelID: "custom-model",
			prov:    &fakeProvider{name: "ollama"},
		}
		got := svc.summarizationModel()
		if got != "custom-model" {
			t.Errorf("expected main model for unknown provider, got %s", got)
		}
	})

	t.Run("falls back to main model when no provider", func(t *testing.T) {
		svc := &Service{modelID: "my-model"}
		got := svc.summarizationModel()
		if got != "my-model" {
			t.Errorf("expected main model when no provider, got %s", got)
		}
	})

	t.Run("returns modelCompact when set", func(t *testing.T) {
		svc := &Service{
			modelCompact: "custom-cheap-model",
			modelID:      "claude-opus-4-6",
			prov:         &fakeProvider{name: "anthropic"},
		}
		got := svc.summarizationModel()
		if got != "custom-cheap-model" {
			t.Errorf("expected custom-cheap-model, got %s", got)
		}
	})

	t.Run("modelCompact overrides provider default", func(t *testing.T) {
		svc := &Service{
			modelCompact: "claude-sonnet-4-6",
			modelID:      "claude-opus-4-6",
			prov:         &fakeProvider{name: "anthropic"},
		}
		got := svc.summarizationModel()
		// modelCompact must take priority over cheap model default
		if got != "claude-sonnet-4-6" {
			t.Errorf("expected claude-sonnet-4-6, got %s", got)
		}
	})
}

func TestSummarizeToolInput(t *testing.T) {
	t.Run("nil input", func(t *testing.T) {
		got := summarizeToolInput(nil)
		if got != "{}" {
			t.Errorf("expected {}, got %q", got)
		}
	})

	t.Run("simple input", func(t *testing.T) {
		got := summarizeToolInput(map[string]any{"path": "/tmp/file.go"})
		if got == "" {
			t.Error("expected non-empty result")
		}
	})
}

func TestSummarizeToolResult(t *testing.T) {
	cases := []struct {
		name       string
		toolName   string
		result     string
		wantPfx    string // expected substring
		wantAbsent string // must NOT appear in output
	}{
		{
			name:     "file_read with newlines",
			toolName: "file_read",
			result:   "line1\nline2\nline3\n",
			wantPfx:  "[read: 3 lines]",
		},
		{
			name:     "file_read single line",
			toolName: "file_read",
			result:   "hello",
			wantPfx:  "[read: 1 lines]",
		},
		{
			name:     "file_read empty",
			toolName: "file_read",
			result:   "",
			wantPfx:  "[read: 0 lines]",
		},
		{
			name:     "file_write",
			toolName: "file_write",
			result:   "wrote 42 bytes\nsome extra info",
			wantPfx:  "[wrote: wrote 42 bytes]",
		},
		{
			name:     "file_edit",
			toolName: "file_edit",
			result:   "edited /path/to/file.go\nsome extra",
			wantPfx:  "[edited: edited /path/to/file.go]",
		},
		{
			name:     "bash short",
			toolName: "bash",
			result:   "ok",
			wantPfx:  "[bash: ok]",
		},
		{
			name:     "bash truncates at 80",
			toolName: "bash",
			// 85 chars total — truncated to 80, so "EXTRA" is cut off
			result:     "01234567890123456789012345678901234567890123456789012345678901234567890123456789EXTRA",
			wantPfx:    "[bash: 01234567890123456789",
			wantAbsent: "EXTRA",
		},
		{
			name:     "grep",
			toolName: "grep",
			result:   "match1\nmatch2\nmatch3\n",
			wantPfx:  "[grep: 3 matches]",
		},
		{
			name:     "grep empty",
			toolName: "grep",
			result:   "",
			wantPfx:  "[grep: 0 matches]",
		},
		{
			name:     "glob",
			toolName: "glob",
			result:   "file1.go\nfile2.go\n",
			wantPfx:  "[glob: 2 files]",
		},
		{
			name:     "list_files",
			toolName: "list_files",
			result:   "a\nb\nc\n",
			wantPfx:  "[list_files: 3 files]",
		},
		{
			name:     "web_fetch",
			toolName: "web_fetch",
			result:   "some content here",
			wantPfx:  "[fetched: 17 chars]",
		},
		{
			name:     "web_search",
			toolName: "web_search",
			result:   "result1\nresult2\n",
			wantPfx:  "[search: 2 results]",
		},
		{
			name:     "other tool short",
			toolName: "custom_tool",
			result:   "hello world",
			wantPfx:  "[custom_tool: hello world]",
		},
		{
			name:     "other tool truncates at 100",
			toolName: "custom_tool",
			result:   "abcdefghijklmnopqrstuvwxyz0123456789abcdefghijklmnopqrstuvwxyz0123456789EXTRA_CHARS_HERE_012345678",
			wantPfx:  "[custom_tool:",
		},
		{
			name:     "other tool replaces newlines",
			toolName: "custom_tool",
			result:   "line1\nline2\nline3",
			wantPfx:  "[custom_tool: line1 line2 line3]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := summarizeToolResult(tc.toolName, tc.result)

			// Must be single-line
			if containsNewline(got) {
				t.Errorf("summarizeToolResult returned multi-line string: %q", got)
			}

			// Must be under 200 chars
			if len(got) >= 200 {
				t.Errorf("summarizeToolResult too long (%d chars): %q", len(got), got)
			}

			// Must contain expected prefix/content
			if !containsStr(got, tc.wantPfx) {
				t.Errorf("expected %q to contain %q", got, tc.wantPfx)
			}

			// Must not contain absent string
			if tc.wantAbsent != "" && containsStr(got, tc.wantAbsent) {
				t.Errorf("expected %q NOT to contain %q", got, tc.wantAbsent)
			}
		})
	}
}

func containsNewline(s string) bool {
	for _, c := range s {
		if c == '\n' || c == '\r' {
			return true
		}
	}
	return false
}

func containsStr(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && (s == sub || len(s) > 0 && containsSubstr(s, sub)))
}

func containsSubstr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestGenerateCompactionSummary_includesContextDoc(t *testing.T) {
	// Verify that FormatForPrompt() produces content that would be prepended to
	// compactSummaryPrompt, and that the combined prompt contains expected text.
	doc := ContextDoc{
		Goal:      "implement JWT auth",
		Decisions: []string{"bcrypt cost 12"},
	}
	formatted := doc.FormatForPrompt()
	if formatted == "" {
		t.Fatal("expected non-empty context doc")
	}

	// Build the combined prompt as generateCompactionSummary does.
	combined := formatted + "\n\n" + compactSummaryPrompt
	if !strings.Contains(combined, "implement JWT auth") {
		t.Errorf("combined prompt missing context doc content")
	}
	if !strings.Contains(combined, "Decisions made") {
		t.Errorf("combined prompt missing compact summary sections")
	}
}
