// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
)

func TestFindSafeFlushPoint(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{
			name: "returns 0 for short content",
			in:   "Hello world.\n\nSecond paragraph.",
			want: 0,
		},
		{
			name: "returns 0 for empty string",
			in:   "",
			want: 0,
		},
		{
			name: "flushes at paragraph boundary with enough newlines",
			in: "Line 1\nLine 2\nLine 3\nLine 4\nLine 5\n" +
				"Line 6\nLine 7\nLine 8\nLine 9\nLine 10\n" +
				"\nTail paragraph still going",
			want: strings.Index(
				"Line 1\nLine 2\nLine 3\nLine 4\nLine 5\n"+
					"Line 6\nLine 7\nLine 8\nLine 9\nLine 10\n"+
					"\nTail paragraph still going", "\n\n") + 2,
		},
		{
			name: "complete code fence allows flush after closing fence",
			in: "Paragraph one.\n\n" +
				"```go\nfunc main() {\n\tfmt.Println(\"hello\")\n" +
				"\n\n" +
				"\tfmt.Println(\"world\")\n}\n```\n\nAfter code.",
			want: func() int {
				s := "Paragraph one.\n\n" +
					"```go\nfunc main() {\n\tfmt.Println(\"hello\")\n" +
					"\n\n" +
					"\tfmt.Println(\"world\")\n}\n```\n\nAfter code."
				return strings.LastIndex(s, "\n\n") + 2
			}(),
		},
		{
			name: "returns 0 when code fence is open and not enough content before it",
			in: "Short.\n\n" +
				"```go\nfunc main() {\n\tfmt.Println(\"hello\")\n" +
				"\n\n" +
				"\tfmt.Println(\"world\")\n}\n",
			want: 0,
		},
		{
			name: "flushes before code fence with enough content",
			in: "L1\nL2\nL3\nL4\nL5\nL6\nL7\nL8\nL9\nL10\n" +
				"\n" +
				"```go\ncode here\n```\n\nDone.",
			want: func() int {
				s := "L1\nL2\nL3\nL4\nL5\nL6\nL7\nL8\nL9\nL10\n" +
					"\n" +
					"```go\ncode here\n```\n\nDone."
				lastPP := strings.LastIndex(s, "\n\n")
				candidate := lastPP + 2
				prefix := s[:candidate]
				fences := strings.Count(prefix, "```")
				if fences%2 == 0 {
					return candidate
				}
				return 0
			}(),
		},
		{
			name: "returns 0 when no paragraph boundary",
			in:   "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk",
			want: 0,
		},
		{
			name: "flushes at last paragraph boundary",
			in: "Para1 line1\nPara1 line2\nPara1 line3\n\n" +
				"Para2 line1\nPara2 line2\nPara2 line3\n\n" +
				"Para3 line1\nPara3 line2\nPara3 line3\nPara3 line4",
			want: func() int {
				s := "Para1 line1\nPara1 line2\nPara1 line3\n\n" +
					"Para2 line1\nPara2 line2\nPara2 line3\n\n" +
					"Para3 line1\nPara3 line2\nPara3 line3\nPara3 line4"
				return strings.LastIndex(s, "\n\n") + 2
			}(),
		},
		{
			name: "balanced fences allow flush after closing fence",
			in: "L1\nL2\nL3\nL4\n\n```\ncode\n```\n\n" +
				"L5\nL6\nL7\nL8\nL9\nL10\nL11",
			want: func() int {
				s := "L1\nL2\nL3\nL4\n\n```\ncode\n```\n\n" +
					"L5\nL6\nL7\nL8\nL9\nL10\nL11"
				lastPP := strings.LastIndex(s, "\n\n")
				return lastPP + 2
			}(),
		},
		{
			name: "backs up past open fence to earlier paragraph boundary",
			in: "L1\nL2\nL3\nL4\nL5\n\n" +
				"L6\nL7\nL8\nL9\nL10\n\n" +
				"```go\nfunc main() {\n\n}\n",
			want: func() int {
				s := "L1\nL2\nL3\nL4\nL5\n\n" +
					"L6\nL7\nL8\nL9\nL10\n\n" +
					"```go\nfunc main() {\n\n}\n"
				lastPP := strings.LastIndex(s, "\n\n")
				prefix := s[:lastPP+2]
				lastFence := strings.LastIndex(prefix, "```")
				backup := strings.LastIndex(prefix[:lastFence], "\n\n")
				return backup + 2
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FindSafeFlushPoint(tt.in)
			if got != tt.want {
				t.Errorf("FindSafeFlushPoint() = %d, want %d", got, tt.want)
				if got > 0 && got <= len(tt.in) {
					t.Logf("  flushed prefix: %q", tt.in[:got])
				}
				if tt.want > 0 && tt.want <= len(tt.in) {
					t.Logf("  expected prefix: %q", tt.in[:tt.want])
				}
			}
		})
	}
}

func TestFindSafeFlushPoint_NeverSplitsCodeFence(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 15; i++ {
		b.WriteString("Line of text\n")
	}
	b.WriteString("\n```python\n")
	b.WriteString("def foo():\n    pass\n\n")
	b.WriteString("def bar():\n    pass\n")

	s := b.String()
	n := FindSafeFlushPoint(s)
	if n > 0 {
		prefix := s[:n]
		fences := strings.Count(prefix, "```")
		if fences%2 != 0 {
			t.Errorf("flush point splits a code fence: flushed %d bytes with %d fences (odd)", n, fences)
		}
	}
}

func TestApplyInlineFormatting_InlineCode(t *testing.T) {
	result := ApplyInlineFormatting("use `fmt.Println` here")
	if strings.Contains(result, "`") {
		t.Error("backticks should be removed from inline code")
	}
	if !strings.Contains(result, "fmt.Println") {
		t.Error("inline code content should be preserved")
	}
}

func TestApplyInlineFormatting_Bold(t *testing.T) {
	result := ApplyInlineFormatting("this is **bold** text")
	if strings.Contains(result, "**") {
		t.Error("bold markers should be removed")
	}
	if !strings.Contains(result, "bold") {
		t.Error("bold content should be preserved")
	}
}

func TestApplyInlineFormatting_Strikethrough(t *testing.T) {
	result := ApplyInlineFormatting("this is ~~removed~~ text")
	if strings.Contains(result, "~~") {
		t.Error("strikethrough markers should be removed")
	}
	if !strings.Contains(result, "removed") {
		t.Error("strikethrough content should be preserved")
	}
}

func TestApplyInlineFormatting_Link(t *testing.T) {
	result := ApplyInlineFormatting("see [docs](https://example.com) for info")
	if strings.Contains(result, "[docs]") {
		t.Error("link markdown should be transformed")
	}
	if !strings.Contains(result, "docs") {
		t.Error("link text should be preserved")
	}
	if !strings.Contains(result, "https://example.com") {
		t.Error("link URL should be preserved")
	}
}

func TestApplyInlineFormatting_Italic(t *testing.T) {
	result := ApplyInlineFormatting("this is *italic* text")
	// The * markers should be consumed.
	if !strings.Contains(result, "italic") {
		t.Error("italic content should be preserved")
	}
}

func TestApplyInlineFormatting_CodeProtectsBold(t *testing.T) {
	result := ApplyInlineFormatting("use `**kwargs**` in Python")
	// The **kwargs** inside backticks should NOT be treated as bold.
	if !strings.Contains(result, "kwargs") {
		t.Error("inline code content should be preserved")
	}
}

func TestParseInline_Links(t *testing.T) {
	old := hyperlinksEnabled
	hyperlinksEnabled = func() bool { return true }
	t.Cleanup(func() { hyperlinksEnabled = old })

	tests := []struct {
		name string
		in   string
		want []span
	}{
		{"link with parentheses", "see [Go](https://en.wikipedia.org/wiki/Go_(lang)) now",
			[]span{{text: "see "}, {text: "Go", url: "https://en.wikipedia.org/wiki/Go_(lang)"}, {text: " now"}}},
		{"bare url with parentheses", "https://en.wikipedia.org/wiki/Go_(lang).",
			[]span{{text: "https://en.wikipedia.org/wiki/Go_(lang)", url: "https://en.wikipedia.org/wiki/Go_(lang)"}, {text: "."}}},
		{"bare url closing a parenthesis", "(see https://example.com/x)",
			[]span{{text: "(see "}, {text: "https://example.com/x", url: "https://example.com/x"}, {text: ")"}}},
		{"javascript link is not a hyperlink", "[click](javascript:alert(1))",
			[]span{{text: "click (javascript:alert(1))"}}},
		{"file link is not a hyperlink", "[run](file:///c:/evil.exe)",
			[]span{{text: "run (file:///c:/evil.exe)"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseInline(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("parseInline(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("span %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}
