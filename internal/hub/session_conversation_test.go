// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTranscriptConversation(t *testing.T) {
	long := strings.Repeat("x", toolDetailChars+10)
	body := `[` +
		`{"Role":"system","Content":"rules"},` +
		`{"Role":"user","Content":"look at this","created_at":"2026-11-30T10:00:00Z"},` +
		`{"Role":"user","Blocks":[{"type":"image","media_type":"image/png","base64_data":"AAAA"}]},` +
		`{"Role":"assistant","Blocks":[{"type":"thinking","text":"secret-thinking"},{"type":"text","text":"reading"},` +
		`{"type":"tool_use","tool_use_id":"a","tool_name":"read","tool_input":{"file_path":"main.go","limit":20}},` +
		`{"type":"tool_use","tool_use_id":"b","tool_name":"bash","tool_input":{"command":"` + long + `"}}]},` +
		`{"Role":"user","Blocks":[{"type":"tool_result","tool_use_id":"a","tool_result":"` + long + `"},` +
		`{"type":"tool_result","tool_use_id":"b","tool_result":"boom","is_error":true},` +
		`{"type":"tool_result","tool_use_id":"unknown","tool_result":"orphan"}]},` +
		`{"Role":"assistant","Blocks":[{"type":"tool_use","tool_use_id":"c","tool_name":"grep","tool_input":{"pattern":"TODO"}}]}` +
		`]`
	entries, err := transcriptConversation(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for i, e := range entries {
		if e.Index != i {
			t.Fatalf("entry %d has index %d", i, e.Index)
		}
		kinds = append(kinds, e.Role+":"+e.Kind)
	}
	if got := strings.Join(kinds, ","); got != "user:text,user:text,assistant:text,assistant:tool,assistant:tool,assistant:tool" {
		t.Fatalf("entries = %s", got)
	}
	t.Run("keeps message times", func(t *testing.T) {
		if entries[0].At.IsZero() || !entries[1].At.IsZero() {
			t.Fatalf("times = %v, %v", entries[0].At, entries[1].At)
		}
	})
	t.Run("shows images as a placeholder and never thinking", func(t *testing.T) {
		if entries[1].Text != "[image]" || entries[2].Text != "reading" {
			t.Fatalf("texts = %q, %q", entries[1].Text, entries[2].Text)
		}
		for _, e := range entries {
			if strings.Contains(e.Text, "secret") || strings.Contains(e.Text, "AAAA") {
				t.Fatalf("entry leaked %q", e.Text)
			}
		}
	})
	t.Run("attaches each result to its call, cut to the detail limit", func(t *testing.T) {
		read, bash, grep := entries[3].Tool, entries[4].Tool, entries[5].Tool
		if read.Summary != "main.go" || !read.Done || !read.OutputTruncated || utf8.RuneCountInString(read.Output) != toolDetailChars {
			t.Fatalf("read = %+v", read)
		}
		if !bash.Done || !bash.Error || bash.Output != "boom" || !bash.InputTruncated || utf8.RuneCountInString(bash.Input) != toolDetailChars {
			t.Fatalf("bash = %+v", bash)
		}
		if !strings.HasSuffix(bash.Summary, "…") || utf8.RuneCountInString(bash.Summary) > toolSummaryChars+1 {
			t.Fatalf("bash summary = %q", bash.Summary)
		}
		if grep.Done || grep.Output != "" || grep.Summary != "TODO" {
			t.Fatalf("a call without a result = %+v", grep)
		}
	})
}

func TestToolSummary(t *testing.T) {
	tests := []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"prefers the command", map[string]any{"description": "list", "command": "ls -la"}, "ls -la"},
		{"joins lines and spaces", map[string]any{"command": "echo a\n   echo b"}, "echo a echo b"},
		{"falls back to the first string field by name", map[string]any{"zeta": "z", "alpha": "a", "count": 3}, "a"},
		{"is empty without strings", map[string]any{"count": 3}, ""},
		{"is empty without input", nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolSummary(tc.input); got != tc.want {
				t.Fatalf("toolSummary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConversationWindow(t *testing.T) {
	entries := make([]conversationEntry, 120)
	for i := range entries {
		entries[i].Index = i
	}
	tests := []struct {
		name                     string
		start, limit             string
		wantStart, wantLen, last int
	}{
		{"defaults to the latest page", "", "", 70, conversationPage, 119},
		{"starts where asked", "10", "5", 10, 5, 14},
		{"caps the page size", "0", "100000", 0, 120, 119},
		{"clamps a start past the end", "500", "10", 120, 0, -1},
		{"clamps a negative start", "-4", "3", 0, 3, 2},
		{"ignores a bad limit", "0", "zero", 0, conversationPage, conversationPage - 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := conversationWindow(entries, tc.start, tc.limit)
			if page.Total != 120 || page.Start != tc.wantStart || len(page.Entries) != min(tc.wantLen, conversationMaxPage) {
				t.Fatalf("page start %d, %d entries, total %d", page.Start, len(page.Entries), page.Total)
			}
			if tc.last >= 0 && page.Entries[len(page.Entries)-1].Index != tc.last {
				t.Fatalf("last entry = %d, want %d", page.Entries[len(page.Entries)-1].Index, tc.last)
			}
		})
	}
	t.Run("an empty conversation has an empty page", func(t *testing.T) {
		page := conversationWindow(nil, "", "")
		if page.Total != 0 || page.Start != 0 || len(page.Entries) != 0 {
			t.Fatalf("page = %+v", page)
		}
	})
}
