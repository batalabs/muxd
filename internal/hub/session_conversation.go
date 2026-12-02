// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// conversationPage is how many entries a conversation page holds unless
	// the browser asks for fewer; conversationMaxPage caps what it may ask.
	conversationPage    = 50
	conversationMaxPage = 200
	// conversationTextChars caps one message's text in the conversation.
	conversationTextChars = 20000
	// toolSummaryChars and toolDetailChars cap a tool call's one-line
	// summary and its shown input and output.
	toolSummaryChars = 100
	toolDetailChars  = 2000
)

// sessionConversation is one page of a session's full conversation: the
// entries from Start, and how many entries the conversation has in all.
type sessionConversation struct {
	Entries []conversationEntry `json:"entries"`
	Start   int                 `json:"start"`
	Total   int                 `json:"total"`
	Error   string              `json:"error,omitempty"`
}

// conversationEntry is a message's text or one tool call. Index is the
// entry's place in the whole conversation, so pages can be merged.
type conversationEntry struct {
	Index     int        `json:"index"`
	Role      string     `json:"role"`
	Kind      string     `json:"kind"`
	At        time.Time  `json:"at,omitzero"`
	Text      string     `json:"text,omitempty"`
	Truncated bool       `json:"truncated,omitempty"`
	Tool      *toolEntry `json:"tool,omitempty"`
}

// toolEntry is a tool call with its result, when the worker has one. Input
// and output are cut to toolDetailChars; thinking is never included.
type toolEntry struct {
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	Input           string `json:"input"`
	InputTruncated  bool   `json:"input_truncated,omitempty"`
	Output          string `json:"output,omitempty"`
	OutputTruncated bool   `json:"output_truncated,omitempty"`
	Error           bool   `json:"error,omitempty"`
	Done            bool   `json:"done"`
}

const conversationOffline = "The conversation is unavailable while the worker is offline."

// accountSessionMessages answers GET .../{workerID}/{sessionID}/messages for
// the member's own session.
func (h *Hub) accountSessionMessages(w http.ResponseWriter, r *http.Request, member hubDevice) {
	src, row, _, ok := h.memberSession(w, r, member)
	if ok {
		h.writeConversation(w, r, src, row.WorkerOnline)
	}
}

// writeConversation answers one conversation page: ?start= picks the first
// entry, the latest page when absent, and ?limit= the page size.
func (h *Hub) writeConversation(w http.ResponseWriter, r *http.Request, src sessionSource, online bool) {
	page := sessionConversation{Entries: []conversationEntry{}}
	if !online {
		page.Error = conversationOffline
		writePageJSON(w, page)
		return
	}
	entries, err := h.workerConversation(r.Context(), src)
	if err != nil {
		h.logf("session conversation: worker %s: %v", src.node.ID, err)
		page.Error = "The conversation is unavailable: the worker did not answer."
		writePageJSON(w, page)
		return
	}
	writePageJSON(w, conversationWindow(entries, r.URL.Query().Get("start"), r.URL.Query().Get("limit")))
}

// conversationWindow returns the page of entries the query asks for.
func conversationWindow(entries []conversationEntry, startParam, limitParam string) sessionConversation {
	limit, err := strconv.Atoi(limitParam)
	if err != nil || limit < 1 {
		limit = conversationPage
	}
	limit = min(limit, conversationMaxPage)
	total := len(entries)
	start, err := strconv.Atoi(startParam)
	if err != nil {
		start = total - limit
	}
	start = max(0, min(start, total))
	end := min(total, start+limit)
	return sessionConversation{Entries: entries[start:end], Start: start, Total: total}
}

func (h *Hub) workerConversation(ctx context.Context, src sessionSource) ([]conversationEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*accountStatsTimeout)
	defer cancel()
	resp, err := h.sessionGet(ctx, src, "/messages", sessionRequestTimeout)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("worker answered %d", resp.StatusCode)
	}
	return transcriptConversation(io.LimitReader(resp.Body, maxWorkerTranscript))
}

// transcriptConversation turns a worker transcript into conversation
// entries: each message's text, then each of its tool calls, with the
// result the next message carries attached to its call.
func transcriptConversation(body io.Reader) ([]conversationEntry, error) {
	entries := []conversationEntry{}
	calls := map[string]int{}
	err := eachWorkerMessage(body, func(msg workerMessage) {
		if msg.Role != "user" && msg.Role != "assistant" {
			return
		}
		add := func(entry conversationEntry) {
			entry.Index, entry.Role, entry.At = len(entries), msg.Role, msg.At
			entries = append(entries, entry)
		}
		if !msg.HasBlocks() {
			if text := strings.TrimSpace(msg.Content); text != "" {
				add(textEntry(text))
			}
			return
		}
		var texts []string
		for _, block := range msg.Blocks {
			switch block.Type {
			case "text":
				if text := strings.TrimSpace(block.Text); text != "" {
					texts = append(texts, text)
				}
			case "image":
				texts = append(texts, "[image]")
			}
		}
		if len(texts) > 0 {
			add(textEntry(strings.Join(texts, "\n\n")))
		}
		for _, block := range msg.Blocks {
			switch block.Type {
			case "tool_use":
				calls[block.ToolUseID] = len(entries)
				add(conversationEntry{Kind: "tool", Tool: toolCall(block.ToolName, block.ToolInput)})
			case "tool_result":
				if at, ok := calls[block.ToolUseID]; ok {
					tool := entries[at].Tool
					tool.Output, tool.OutputTruncated = clip(strings.TrimSpace(block.ToolResult), toolDetailChars)
					tool.Error, tool.Done = block.IsError, true
				}
			}
		}
	})
	return entries, err
}

func textEntry(text string) conversationEntry {
	entry := conversationEntry{Kind: "text"}
	entry.Text, entry.Truncated = clip(text, conversationTextChars)
	return entry
}

// summaryKeys are the tool input fields that best say what a call did, in
// the order they are tried.
var summaryKeys = []string{"command", "file_path", "path", "pattern", "query", "url", "description", "prompt"}

// toolCall describes a tool call: its name, a one-line summary from its most
// telling input, and its input as indented JSON.
func toolCall(name string, input map[string]any) *toolEntry {
	tool := &toolEntry{Name: name}
	if len(input) > 0 {
		data, err := json.MarshalIndent(input, "", "  ")
		if err == nil {
			tool.Input, tool.InputTruncated = clip(string(data), toolDetailChars)
		}
	}
	tool.Summary = toolSummary(input)
	return tool
}

func toolSummary(input map[string]any) string {
	line := func(s string) string {
		s, cut := clip(strings.Join(strings.Fields(s), " "), toolSummaryChars)
		if cut {
			s = strings.TrimSpace(s) + "…"
		}
		return s
	}
	for _, key := range summaryKeys {
		if s, ok := input[key].(string); ok && strings.TrimSpace(s) != "" {
			return line(s)
		}
	}
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if s, ok := input[key].(string); ok && strings.TrimSpace(s) != "" {
			return line(s)
		}
	}
	return ""
}

// clip cuts s to at most n characters and reports whether it cut.
func clip(s string, n int) (string, bool) {
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	return string([]rune(s)[:n]), true
}
