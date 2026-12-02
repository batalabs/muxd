// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2/quick"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

var openFenceRe = regexp.MustCompile("([^\\n])```([A-Za-z0-9_-]*)")
var numberedListRe = regexp.MustCompile(`^(\s*)(\d+)\.\s+(.+)`)
var inlineCodeRe = regexp.MustCompile("`([^`]+)`")
var boldRe = regexp.MustCompile(`\*\*(.+?)\*\*`)
var strikethroughRe = regexp.MustCompile(`~~(.+?)~~`)
var linkRe = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
var hrRe = regexp.MustCompile(`^[-*_]{3,}\s*$`)
var tableRowRe = regexp.MustCompile(`^\s*\|(.+)\|\s*$`)              // rows with outer pipes
var tableRowLooseRe = regexp.MustCompile(`^[^|]*\|[^|]*(\|[^|]*)+$`) // rows without outer pipes (2+ cells)
var tableSepRe = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)+\|?\s*$`)

var knownCodeLangs = map[string]bool{
	"python": true, "py": true, "javascript": true, "js": true, "typescript": true, "ts": true,
	"go": true, "rust": true, "java": true, "c": true, "cpp": true, "c++": true, "csharp": true,
	"cs": true, "json": true, "yaml": true, "yml": true, "bash": true, "sh": true, "shell": true,
	"sql": true, "html": true, "css": true, "xml": true, "markdown": true, "md": true,
}

// WrapWords splits s into lines that fit within width, breaking at word
// boundaries. Words longer than width are hard-broken.
func WrapWords(s string, width int) []string {
	if width < 10 {
		width = 10
	}
	parts := strings.Fields(s)
	if len(parts) == 0 {
		return []string{""}
	}
	lines := make([]string, 0, 8)
	cur := ""
	for _, word := range parts {
		next := word
		if cur != "" {
			next = cur + " " + word
		}
		if len(next) <= width {
			cur = next
			continue
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		for len(word) > width {
			lines = append(lines, word[:width])
			word = word[width:]
		}
		cur = word
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// RenderAssistantLines converts markdown-ish assistant text into styled,
// word-wrapped terminal lines.
func RenderAssistantLines(content string, width int) []string {
	if width < 20 {
		width = 20
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = openFenceRe.ReplaceAllString(normalized, "$1\n```$2")
	rawLines := strings.Split(normalized, "\n")
	r := &assistantRenderer{
		width:    width,
		rawLines: rawLines,
		out:      make([]string, 0, len(rawLines)+8),
		codeBuf:  make([]string, 0, 32),
	}
	for i, raw := range rawLines {
		line := strings.TrimRight(raw, " \t")
		trimmed := strings.TrimSpace(line)
		// Code fences take priority, then tables, then the other blocks.
		if r.codeLine(line, trimmed) || r.tableLine(i, trimmed) {
			continue
		}
		r.textLine(line, trimmed)
	}
	if r.inCode {
		r.out = append(r.out, renderHighlightedCodeBlock(r.codeLang, strings.Join(r.codeBuf, "\n"), width)...)
	}
	if r.inTable {
		r.flushTable()
	}
	return r.out
}

// assistantRenderer holds the state RenderAssistantLines carries from one
// line to the next.
type assistantRenderer struct {
	width    int
	rawLines []string
	out      []string

	inCode                   bool
	codeLang                 string
	firstCodeLinePendingLang bool
	codeBuf                  []string

	inTable      bool
	tableHeaders []string
	tableRows    [][]string
}

func (r *assistantRenderer) flushTable() {
	if len(r.tableHeaders) > 0 && len(r.tableRows) > 0 {
		r.out = append(r.out, RenderTable(r.tableHeaders, r.tableRows, r.width)...)
	}
	r.inTable = false
	r.tableHeaders = nil
	r.tableRows = nil
}

// codeLine handles code fences and the lines inside them. It reports whether
// it consumed the line.
func (r *assistantRenderer) codeLine(line, trimmed string) bool {
	if strings.HasPrefix(trimmed, "```") {
		if r.inTable {
			r.flushTable()
		}
		if !r.inCode {
			r.inCode = true
			r.codeLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			r.firstCodeLinePendingLang = r.codeLang == ""
			if r.codeLang == "" {
				r.codeLang = "text"
			}
			r.codeBuf = r.codeBuf[:0]
		} else {
			r.out = append(r.out, renderHighlightedCodeBlock(r.codeLang, strings.Join(r.codeBuf, "\n"), r.width)...)
			r.inCode = false
			r.codeLang = ""
			r.firstCodeLinePendingLang = false
			r.codeBuf = r.codeBuf[:0]
		}
		return true
	}
	if !r.inCode {
		return false
	}
	if r.firstCodeLinePendingLang {
		r.firstCodeLinePendingLang = false
		candidate := strings.ToLower(strings.TrimSpace(trimmed))
		if knownCodeLangs[candidate] {
			r.codeLang = candidate
			return true
		}
	}
	r.codeBuf = append(r.codeBuf, line)
	return true
}

// tableLine accumulates table rows and detects table starts. It reports
// whether it consumed the line.
func (r *assistantRenderer) tableLine(i int, trimmed string) bool {
	isTableRow := tableRowRe.MatchString(trimmed) || tableRowLooseRe.MatchString(trimmed)

	if r.inTable {
		if tableSepRe.MatchString(trimmed) {
			// Skip separator line (already consumed headers).
			return true
		}
		if isTableRow {
			cells := ParseTableRow(trimmed)
			// Pad or truncate to match header count.
			for len(cells) < len(r.tableHeaders) {
				cells = append(cells, "")
			}
			if len(cells) > len(r.tableHeaders) {
				cells = cells[:len(r.tableHeaders)]
			}
			r.tableRows = append(r.tableRows, cells)
			return true
		}
		// Non-table line while in table. During streaming a new row
		// may be arriving incomplete (not enough pipes yet). If this
		// is the last non-empty line, skip it so it doesn't flash as
		// plain text below the table.
		if isLastNonEmptyLine(r.rawLines, i) {
			return true
		}
		// Otherwise the table is done -- flush and fall through.
		r.flushTable()
	}

	// Detect table start: current line contains pipes and next line is a separator.
	if isTableRow {
		if i+1 < len(r.rawLines) && tableSepRe.MatchString(strings.TrimSpace(r.rawLines[i+1])) {
			r.inTable = true
			r.tableHeaders = ParseTableRow(trimmed)
			r.tableRows = nil
			return true
		}
		// During streaming the header may arrive before the separator.
		// If this pipe-containing line is the last non-empty line, skip
		// it so it doesn't flash as plain text. It will render properly
		// once the separator arrives on the next delta.
		if isLastNonEmptyLine(r.rawLines, i) {
			return true
		}
	}
	return false
}

// textLine renders a line outside code blocks and tables.
func (r *assistantRenderer) textLine(line, trimmed string) {
	width := r.width
	switch {
	case trimmed == "":
		r.out = append(r.out, "")
	case hrRe.MatchString(trimmed):
		r.out = append(r.out, HrStyle.Render(strings.Repeat("─", width)))
	case strings.HasPrefix(trimmed, ">"):
		quoteText := strings.TrimSpace(strings.TrimLeft(trimmed, "> "))
		for _, wl := range wrapInline(quoteText, width-2) {
			r.out = append(r.out, BlockquoteMarkStyle.Render("> ")+BlockquoteStyle.Render(wl))
		}
	case isHeadingLine(trimmed):
		level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
		headingText := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		for _, wl := range wrapInline(headingText, width) {
			r.out = append(r.out, headingStyle(level).Render(wl))
		}
	default:
		if r.listLine(line) {
			return
		}
		r.out = append(r.out, wrapInline(strings.TrimSpace(line), width)...)
	}
}

// headingStyle styles markdown headings: level 1 in the accent, level 2 in
// bright text, deeper levels muted.
func headingStyle(level int) lipgloss.Style {
	switch level {
	case 1:
		return HeadingStyle.Foreground(colAccent)
	case 2:
		return HeadingStyle
	}
	return HeadingStyle.Foreground(colMuted)
}

// isHeadingLine reports whether trimmed is a markdown heading (# to ######).
func isHeadingLine(trimmed string) bool {
	for _, prefix := range []string{"###### ", "##### ", "#### ", "### ", "## ", "# "} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// listLine renders bullet and numbered list items, which nest by
// indentation. It reports whether line was a list item.
func (r *assistantRenderer) listLine(line string) bool {
	if indent, item, ok := ParseBulletLine(line); ok {
		indentStr := strings.Repeat(" ", indent)
		marker := BulletStyle.Render(bulletForDepth(indent) + " ")
		if box, rest, ok := taskItem(item); ok {
			marker, item = box, rest
		}
		r.appendListItem(indentStr, marker, indentStr+"  ", wrapInline(item, r.width-2-indent))
		return true
	}
	if match := numberedListRe.FindStringSubmatch(line); match != nil {
		leadingSpaces := len(match[1])
		indentStr := strings.Repeat(" ", leadingSpaces)
		prefix := match[2] + ". "
		wrapped := wrapInline(match[3], r.width-len(prefix)-leadingSpaces)
		r.appendListItem(indentStr, BulletStyle.Render(prefix), indentStr+strings.Repeat(" ", len(prefix)), wrapped)
		return true
	}
	return false
}

// appendListItem writes a wrapped list item: the marker on the first line and
// continuation lines aligned under the item text.
func (r *assistantRenderer) appendListItem(indent, marker, contIndent string, wrapped []string) {
	if len(wrapped) == 0 {
		return
	}
	r.out = append(r.out, indent+marker+wrapped[0])
	for _, wl := range wrapped[1:] {
		r.out = append(r.out, contIndent+wl)
	}
}

// bulletForDepth varies the bullet with nesting: •, ◦, ‣.
func bulletForDepth(indent int) string {
	switch (indent / 2) % 3 {
	case 1:
		return "◦"
	case 2:
		return "‣"
	}
	return "•"
}

// taskItem recognizes "[ ] text" and "[x] text" list items and returns the
// checkbox marker.
func taskItem(item string) (marker, rest string, ok bool) {
	switch {
	case strings.HasPrefix(item, "[ ] "):
		return todoOpenStyle.Render(glyphTodo + " "), item[4:], true
	case strings.HasPrefix(item, "[x] "), strings.HasPrefix(item, "[X] "):
		return okStyle.Render(glyphTodoDone + " "), item[4:], true
	}
	return "", "", false
}

// isLastNonEmptyLine returns true if rawLines[i] is the last line that
// contains non-whitespace content.
func isLastNonEmptyLine(rawLines []string, i int) bool {
	for j := i + 1; j < len(rawLines); j++ {
		if strings.TrimSpace(rawLines[j]) != "" {
			return false
		}
	}
	return true
}

// countLeadingWhitespace returns the number of visual spaces at the start of
// a line (tabs count as 2 spaces).
func countLeadingWhitespace(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			n++
		case '\t':
			n += 2
		default:
			return n
		}
	}
	return n
}

// ParseBulletLine detects a bullet list line (-, +, or *) with optional
// leading whitespace for nesting. Returns the indent level in spaces,
// the item text, and whether it matched.
func ParseBulletLine(line string) (indent int, item string, ok bool) {
	// Count leading whitespace.
	indent = countLeadingWhitespace(line)
	rest := line[indent:]
	if strings.HasPrefix(rest, "- ") || strings.HasPrefix(rest, "+ ") {
		return indent, strings.TrimSpace(rest[2:]), true
	}
	if strings.HasPrefix(rest, "* ") && !hrRe.MatchString(strings.TrimSpace(rest)) {
		return indent, strings.TrimSpace(rest[2:]), true
	}
	return 0, "", false
}

// TruncateToWidth truncates s to fit within maxWidth visible columns,
// handling multi-byte characters safely.
func TruncateToWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	return ansi.Truncate(s, maxWidth, "")
}

// renderHighlightedCodeBlock syntax-highlights a fenced code block using
// Chroma and prepends subtle line numbers with a gutter.
func renderHighlightedCodeBlock(lang string, code string, width int) []string {
	_ = width // reserved for future line-wrapping
	if lang == "" || lang == "text" {
		lang = "plaintext"
	}

	hlLines := strings.Split(strings.TrimSuffix(highlightCode(code, lang), "\n"), "\n")
	if len(hlLines) == 0 {
		hlLines = []string{""}
	}

	out := make([]string, 0, len(hlLines))
	for i, line := range hlLines {
		lineNo := CodeGutterStyle.Render(fmt.Sprintf("%3d", i+1))
		gutter := CodeGutterStyle.Render(" \u2502 ")
		out = append(out, lineNo+gutter+line)
	}
	return out
}

// codeFormatter picks chroma's terminal formatter for the colour depth
// lipgloss detected, or "" when colour is off (NO_COLOR or not a terminal).
func codeFormatter() string {
	switch lipgloss.ColorProfile() {
	case termenv.TrueColor:
		return "terminal16m"
	case termenv.ANSI256:
		return "terminal256"
	case termenv.ANSI:
		return "terminal16"
	}
	return ""
}

// highlightCode syntax-highlights code with chroma at the terminal's colour
// depth. Without colour it returns the code unchanged; the line-number
// gutter keeps it readable.
func highlightCode(code, lang string) string {
	formatter := codeFormatter()
	if formatter == "" {
		return code
	}
	var b bytes.Buffer
	if err := quick.Highlight(&b, code, lang, formatter, "dracula"); err != nil {
		b.Reset()
		if err := quick.Highlight(&b, code, "plaintext", formatter, "dracula"); err != nil {
			return code
		}
	}
	return b.String()
}
