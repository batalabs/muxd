// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

// spanStyle is a set of inline markdown styles.
type spanStyle uint8

const (
	stBold spanStyle = 1 << iota
	stItalic
	stCode
	stStrike
)

// span is a run of inline text with one style; url makes it a link.
type span struct {
	text string
	st   spanStyle
	url  string
}

// hyperlinksEnabled reports whether links are drawn as OSC 8 hyperlinks. On
// plain (no colour) output the URL is printed after the text instead.
var hyperlinksEnabled = func() bool { return lipgloss.ColorProfile() != termenv.Ascii }

// parseInline splits one paragraph of markdown into styled spans: `code`,
// [links](url), bare http(s) URLs, **bold**, *italic* and ~~strike~~. Spans
// may cover several words, so styles survive line wrapping.
func parseInline(s string) []span {
	var out []span
	parseInlineInto(&out, s, 0)
	return mergeSpans(out)
}

func parseInlineInto(out *[]span, s string, base spanStyle) {
	var plain strings.Builder
	flush := func() {
		if plain.Len() > 0 {
			*out = append(*out, span{text: plain.String(), st: base})
			plain.Reset()
		}
	}
	for i := 0; i < len(s); {
		if n, sp, ok := inlineToken(s[i:], base, i == 0 || s[i-1] == ' '); ok {
			flush()
			if sp != nil {
				*out = append(*out, sp...)
			}
			i += n
			continue
		}
		if inner, n, ok := delimited(s[i:], "**"); ok {
			flush()
			parseInlineInto(out, inner, base|stBold)
			i += n
			continue
		}
		if inner, n, ok := delimited(s[i:], "~~"); ok {
			flush()
			parseInlineInto(out, inner, base|stStrike)
			i += n
			continue
		}
		if inner, n, ok := italicAt(s[i:]); ok {
			flush()
			parseInlineInto(out, inner, base|stItalic)
			i += n
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		plain.WriteString(s[i : i+size])
		i += size
	}
	flush()
}

// inlineToken matches code spans, links and bare URLs at the start of s.
func inlineToken(s string, base spanStyle, wordStart bool) (int, []span, bool) {
	switch {
	case s[0] == '`':
		if end := strings.IndexByte(s[1:], '`'); end > 0 {
			return end + 2, []span{{text: s[1 : end+1], st: base | stCode}}, true
		}
	case s[0] == '[':
		if text, url, n, ok := linkAt(s); ok {
			return n, linkSpans(text, url, base), true
		}
	case wordStart && (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")):
		end := strings.IndexAny(s, " \t")
		if end < 0 {
			end = len(s)
		}
		url := trimURLEnd(s[:end])
		return len(url), linkSpans(url, url, base), true
	}
	return 0, nil, false
}

// linkAt matches [text](url) at the start of s. The URL may contain
// balanced parentheses, as Wikipedia links do, but no whitespace.
func linkAt(s string) (text, url string, n int, ok bool) {
	end := strings.IndexByte(s, ']')
	if end < 2 || strings.IndexByte(s[1:end], '[') >= 0 || end+1 >= len(s) || s[end+1] != '(' {
		return "", "", 0, false
	}
	depth := 0
	for i := end + 2; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n':
			return "", "", 0, false
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
				continue
			}
			if i == end+2 {
				return "", "", 0, false
			}
			return s[1:end], s[end+2 : i], i + 1, true
		}
	}
	return "", "", 0, false
}

// trimURLEnd drops trailing punctuation from a bare URL. A closing
// parenthesis stays when it balances one inside the URL.
func trimURLEnd(url string) string {
	for url != "" {
		last := url[len(url)-1]
		switch {
		case strings.IndexByte(".,;:!?", last) >= 0:
		case last == ')' && strings.Count(url, "(") < strings.Count(url, ")"):
		default:
			return url
		}
		url = url[:len(url)-1]
	}
	return url
}

// linkSpans renders a link as a hyperlink span, or as "text (url)" when
// hyperlinks are off.
// Only http and https targets become hyperlinks; other links show their URL.
func linkSpans(text, url string, base spanStyle) []span {
	if hyperlinksEnabled() && safeLinkURL(url) {
		return []span{{text: text, st: base, url: url}}
	}
	if text == url {
		return []span{{text: text, st: base}}
	}
	return []span{{text: text, st: base}, {text: " (" + url + ")", st: base}}
}

// delimited matches delim…delim at the start of s with non-empty inner text.
func delimited(s, delim string) (string, int, bool) {
	if !strings.HasPrefix(s, delim) {
		return "", 0, false
	}
	end := strings.Index(s[len(delim):], delim)
	if end <= 0 {
		return "", 0, false
	}
	return s[len(delim) : len(delim)+end], end + 2*len(delim), true
}

// italicAt matches *text* where neither marker is part of ** and the text
// does not start with a space (so "a * b * c" stays literal).
func italicAt(s string) (string, int, bool) {
	if len(s) < 3 || s[0] != '*' || s[1] == '*' || s[1] == ' ' {
		return "", 0, false
	}
	end := strings.IndexByte(s[1:], '*')
	if end <= 0 {
		return "", 0, false
	}
	end++
	if end+1 < len(s) && s[end+1] == '*' {
		return "", 0, false
	}
	return s[1:end], end + 1, true
}

func mergeSpans(in []span) []span {
	var out []span
	for _, sp := range in {
		if n := len(out); n > 0 && out[n-1].st == sp.st && out[n-1].url == sp.url {
			out[n-1].text += sp.text
			continue
		}
		out = append(out, sp)
	}
	return out
}

// renderSpans styles spans for one line.
func renderSpans(spans []span) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(renderSpan(sp))
	}
	return b.String()
}

func renderSpan(sp span) string {
	if sp.text == "" {
		return ""
	}
	style := lipgloss.NewStyle()
	switch {
	case sp.st&stCode != 0:
		style = InlineCodeStyle
	case sp.url != "":
		style = LinkTextStyle
	}
	if sp.st&stBold != 0 {
		style = style.Bold(true)
		if sp.st&stCode == 0 && sp.url == "" {
			style = style.Foreground(colEmph)
		}
	}
	if sp.st&stItalic != 0 {
		style = style.Italic(true)
	}
	if sp.st&stStrike != 0 {
		style = style.Strikethrough(true).Foreground(colDim)
	}
	out := style.Render(sp.text)
	if sp.url != "" {
		out = ansi.SetHyperlink(sp.url) + out + ansi.ResetHyperlink()
	}
	return out
}

// ApplyInlineFormatting styles one line of inline markdown.
func ApplyInlineFormatting(s string) string {
	return renderSpans(parseInline(s))
}

// wrapInline parses inline markdown, wraps it to width by display cells and
// styles each line, so bold or links that cross a wrap stay styled.
func wrapInline(s string, width int) []string {
	width = max(width, 10)
	words := splitWords(parseInline(s))
	var lines []string
	var cur [][]span
	curW := 0
	for _, w := range words {
		ww := spansWidth(w)
		if curW > 0 && curW+1+ww > width {
			lines = append(lines, renderWords(cur))
			cur, curW = nil, 0
		}
		for ww > width {
			head, tail := splitSpansAt(w, width-curW)
			cur = append(cur, head)
			lines = append(lines, renderWords(cur))
			cur, curW = nil, 0
			w, ww = tail, spansWidth(tail)
		}
		if curW > 0 {
			curW++
		}
		cur = append(cur, w)
		curW += ww
	}
	if len(cur) > 0 || len(lines) == 0 {
		lines = append(lines, renderWords(cur))
	}
	return lines
}

// splitWords breaks spans into words; a word may mix styles ("**bold**,").
func splitWords(spans []span) [][]span {
	var words [][]span
	var cur []span
	for _, sp := range spans {
		parts := strings.Split(sp.text, " ")
		for i, p := range parts {
			if i > 0 && len(cur) > 0 {
				words = append(words, cur)
				cur = nil
			}
			if p != "" {
				cur = append(cur, span{text: p, st: sp.st, url: sp.url})
			}
		}
	}
	if len(cur) > 0 {
		words = append(words, cur)
	}
	return words
}

func spansWidth(w []span) int {
	n := 0
	for _, sp := range w {
		n += ansi.StringWidth(sp.text)
	}
	return n
}

// splitSpansAt cuts a word after n cells.
func splitSpansAt(w []span, n int) (head, tail []span) {
	n = max(n, 1)
	for i, sp := range w {
		sw := ansi.StringWidth(sp.text)
		if sw <= n {
			head = append(head, sp)
			n -= sw
			continue
		}
		r := []rune(sp.text)
		cut := 0
		for cut < len(r) && ansi.StringWidth(string(r[:cut+1])) <= n {
			cut++
		}
		if cut > 0 {
			head = append(head, span{text: string(r[:cut]), st: sp.st, url: sp.url})
		}
		tail = append([]span{{text: string(r[cut:]), st: sp.st, url: sp.url}}, w[i+1:]...)
		return head, tail
	}
	return head, nil
}

// renderWords joins words with spaces; a space between two words of the
// same style takes that style so underlines and tints stay continuous.
func renderWords(words [][]span) string {
	var flat []span
	for i, w := range words {
		if i > 0 {
			prev, next := flat[len(flat)-1], w[0]
			sp := span{text: " "}
			if prev.st == next.st && prev.url == next.url {
				sp.st, sp.url = prev.st, prev.url
			}
			flat = append(flat, sp)
		}
		flat = append(flat, w...)
	}
	return renderSpans(mergeSpans(flat))
}
