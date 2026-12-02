// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

const (
	// suggestTimeout bounds the follow-up side request.
	suggestTimeout = 8 * time.Second
	// suggestMaxChars is the hard cap on the side request's output. The
	// stream is cancelled once it is exceeded, which keeps the call to a few
	// dozen tokens whatever the provider's default limit is.
	suggestMaxChars = 240
	// suggestMaxLen is the longest suggestion returned to clients.
	suggestMaxLen = 90
	// suggestContextChars caps how much of the last exchange is sent.
	suggestContextChars = 1500
)

const suggestSystem = "You suggest the user's next message to a coding agent. Reply with ONE short imperative request (at most 12 words) the user would plausibly send next, in their voice. No quotes, no preamble. If nothing useful comes to mind, reply NONE."

// errNoExchange means there is no finished exchange to suggest from.
var errNoExchange = errors.New("no finished exchange to suggest from")

// SuggestFollowUp asks a cheap model for one likely next prompt, based on
// the last user message and the agent's last reply. It returns "" when the
// model has nothing useful. It uses model.title when set, like titling.
func (a *Service) SuggestFollowUp(ctx context.Context) (string, error) {
	a.mu.Lock()
	userText, asstText := lastExchange(a.messages)
	model := a.modelTitle
	if model == "" {
		model = a.modelID
	}
	prov, apiKey := a.prov, a.apiKey
	a.mu.Unlock()
	if userText == "" || asstText == "" {
		return "", errNoExchange
	}
	if prov == nil {
		return "", errors.New("no provider configured")
	}
	ctx, cancel := context.WithTimeout(ctx, suggestTimeout)
	defer cancel()
	var out strings.Builder
	callbacks := provider.StreamCallbacks{OnText: func(s string) {
		out.WriteString(s)
		if out.Len() > suggestMaxChars {
			cancel()
		}
	}}
	prompt := "User: " + clip(userText, suggestContextChars) + "\n\nAgent: " + clip(asstText, suggestContextChars)
	msgs := []domain.TranscriptMessage{{Role: "user", Content: prompt}}
	blocks, _, _, err := prov.StreamMessage(ctx, apiKey, model, msgs, nil, suggestSystem, callbacks)
	text := out.String()
	if text == "" {
		for _, b := range blocks {
			if b.Type == "text" {
				text += b.Text
			}
		}
	}
	// A cancelled stream after the cap still yields a usable first line.
	if err != nil && text == "" {
		return "", err
	}
	return cleanSuggestion(text), nil
}

// lastExchange returns the newest plain user message and the assistant text
// that followed it.
func lastExchange(msgs []domain.TranscriptMessage) (user, asst string) {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		switch {
		case m.Role == "assistant" && asst == "":
			asst = strings.TrimSpace(m.TextContent())
		case m.Role == "user" && !isToolResultOnly(m):
			if asst == "" {
				return "", ""
			}
			return strings.TrimSpace(m.TextContent()), asst
		}
	}
	return "", ""
}

func isToolResultOnly(m domain.TranscriptMessage) bool {
	if len(m.Blocks) == 0 {
		return false
	}
	for _, b := range m.Blocks {
		if b.Type != "tool_result" {
			return false
		}
	}
	return true
}

// cleanSuggestion keeps the first line, strips quotes and list markers,
// drops "NONE" and caps the length.
func cleanSuggestion(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	// Drop control characters (C0, DEL, C1) so the side model cannot send
	// terminal escape sequences to the user's terminal.
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimLeft(s, "-*•>0123456789. ")
	s = strings.Trim(strings.TrimSpace(s), "\"'`“”")
	s = strings.Join(strings.Fields(s), " ")
	if strings.EqualFold(strings.TrimRight(s, "."), "none") {
		return ""
	}
	if r := []rune(s); len(r) > suggestMaxLen {
		s = strings.TrimSpace(string(r[:suggestMaxLen-1])) + "…"
	}
	return s
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
