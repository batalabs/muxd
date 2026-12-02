// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/diff"
	"github.com/batalabs/muxd/internal/domain"
)

// Model output, tool output, file names, diffs and error text are untrusted.
// Raw escape sequences in them could move the cursor, retitle the window,
// write the clipboard (OSC 52) or hide part of a command in the permission
// dialog. sanitizeText strips them where that text enters the terminal UI,
// and filterFrame is the last line of defence on every frame: only SGR
// styling and OSC 8 links to http(s) leave View.

// sanitizeText removes escape sequences and control characters from s,
// keeping newlines and tabs.
func sanitizeText(s string) string {
	if !hasControl(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// isControl reports whether r is a C0 or C1 control character other than
// newline and tab, or DEL.
func isControl(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	}
	return false
}

func hasControl(s string) bool {
	for _, r := range s {
		if isControl(r) {
			return true
		}
	}
	return false
}

// sanitizeToolResult is sanitizeText for a tool result. It keeps the
// diff.DiffSentinel that separates an edit's summary from its diff, which
// would otherwise lose its NUL bytes and hide the diff.
func sanitizeToolResult(s string) string {
	parts := strings.Split(s, diff.DiffSentinel)
	for i, p := range parts {
		parts[i] = sanitizeText(p)
	}
	return strings.Join(parts, diff.DiffSentinel)
}

// sanitizeValue sanitizes the strings inside a decoded JSON value (tool
// input) and returns a copy; the original is left untouched.
func sanitizeValue(v any) any {
	switch t := v.(type) {
	case string:
		return sanitizeText(t)
	case map[string]any:
		return sanitizeMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = sanitizeValue(e)
		}
		return out
	}
	return v
}

func sanitizeMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[sanitizeText(k)] = sanitizeValue(v)
	}
	return out
}

// sanitizeMessage returns a copy of msg whose displayed text is sanitized.
// Fields that are not shown (signatures, image data) are kept as they are.
func sanitizeMessage(msg domain.TranscriptMessage) domain.TranscriptMessage {
	msg.Content = sanitizeText(msg.Content)
	if len(msg.Blocks) == 0 {
		return msg
	}
	blocks := make([]domain.ContentBlock, len(msg.Blocks))
	for i, b := range msg.Blocks {
		b.Text = sanitizeText(b.Text)
		b.ToolName = sanitizeText(b.ToolName)
		b.ToolResult = sanitizeToolResult(b.ToolResult)
		b.ImagePath = sanitizeText(b.ImagePath)
		b.ToolInput = sanitizeMap(b.ToolInput)
		blocks[i] = b
	}
	msg.Blocks = blocks
	return msg
}

// sanitizeAgentMsg cleans the untrusted text carried by agent events
// before the model stores or renders it.
func sanitizeAgentMsg(msg any) any {
	switch m := msg.(type) {
	case StreamDeltaMsg:
		m.Text = sanitizeText(m.Text)
		return m
	case ThinkingDeltaMsg:
		m.Text = sanitizeText(m.Text)
		return m
	case ToolStatusMsg:
		m.Name = sanitizeText(m.Name)
		m.Input = sanitizeMap(m.Input)
		return m
	case ToolResultMsg:
		m.Name = sanitizeText(m.Name)
		m.Result = sanitizeToolResult(m.Result)
		return m
	case AskUserMsg:
		m.Prompt = sanitizeText(m.Prompt)
		return m
	case RetryingMsg:
		m.Message = sanitizeText(m.Message)
		return m
	case TitledMsg:
		m.Title = sanitizeText(m.Title)
		m.Tags = sanitizeText(m.Tags)
		return m
	case ConsultResponseMsg:
		m.Model = sanitizeText(m.Model)
		m.Text = sanitizeText(m.Text)
		return m
	}
	return msg
}

// safeLinkURL reports whether url may be the target of an OSC 8 link: an
// http or https URL with no control characters or spaces.
func safeLinkURL(url string) bool {
	lower := strings.ToLower(url)
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return false
	}
	for _, r := range url {
		if r == ' ' || r == '\n' || r == '\t' || isControl(r) {
			return false
		}
	}
	return true
}

// filterFrame drops every escape sequence from a rendered frame except SGR
// styling (CSI … m) and OSC 8 hyperlinks with a safe target, and every
// control character except newline and tab.
func filterFrame(s string) string {
	if !hasControl(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
			n, keep := escapeAt(s[i:])
			if keep {
				b.WriteString(s[i : i+n])
			}
			i += n
			continue
		}
		if c < 0x20 || c == 0x7f {
			if c == '\n' || c == '\t' {
				b.WriteByte(c)
			}
			i++
			continue
		}
		// C1 controls arrive UTF-8 encoded as 0xC2 0x80–0x9F.
		if c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			i += 2
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// escapeAt measures the escape sequence at the start of s (s[0] is ESC)
// and reports whether filterFrame keeps it.
func escapeAt(s string) (int, bool) {
	if len(s) < 2 {
		return len(s), false
	}
	switch s[1] {
	case '[':
		return csiAt(s)
	case ']':
		n, payload := stringSeqAt(s)
		return n, keepOSC(payload)
	case 'P', 'X', '^', '_':
		n, _ := stringSeqAt(s)
		return n, false
	}
	return 2, false
}

// csiAt measures a CSI sequence and keeps it only when it is SGR.
func csiAt(s string) (int, bool) {
	sgr := true
	for i := 2; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 0x40 && c <= 0x7e:
			return i + 1, sgr && c == 'm'
		case c >= '0' && c <= '9', c == ';', c == ':':
		case c >= 0x20 && c <= 0x3f:
			sgr = false
		default:
			// Not a valid CSI byte: drop the introducer only.
			return i, false
		}
	}
	return len(s), false
}

// stringSeqAt measures an OSC, DCS, SOS, PM or APC sequence, which ends at
// BEL or ST (ESC \), and returns its payload.
func stringSeqAt(s string) (int, string) {
	for i := 2; i < len(s); i++ {
		switch {
		case s[i] == 0x07:
			return i + 1, s[2:i]
		case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\':
			return i + 2, s[2:i]
		}
	}
	return len(s), ""
}

// keepOSC keeps OSC 8 hyperlinks whose target is safe, and link resets.
func keepOSC(payload string) bool {
	rest, ok := strings.CutPrefix(payload, "8;")
	if !ok {
		return false
	}
	_, url, ok := strings.Cut(rest, ";")
	if !ok {
		return false
	}
	return url == "" || safeLinkURL(url)
}
