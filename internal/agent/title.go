// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// generateAndSetTitle generates a title for the session. If model.title is
// configured, it uses a cheap LLM call to produce a concise title. Otherwise
// it falls back to truncating the first user message. Skipped entirely if the
// user has manually renamed the session.
func (a *Service) generateAndSetTitle(asstText string, onEvent EventFunc) {
	a.mu.Lock()
	if a.userRenamed {
		a.mu.Unlock()
		return
	}
	var userText string
	for _, tmsg := range a.messages {
		if tmsg.Role == "user" {
			userText = tmsg.TextContent()
			break
		}
	}
	titleModel := a.modelTitle
	a.mu.Unlock()

	if userText == "" {
		return
	}

	// Default to the main model when model.title is not configured.
	if titleModel == "" {
		titleModel = a.modelID
	}

	onEvent(Event{Kind: EventToolStart, ToolUseID: "internal_title", ToolName: "generate_title"})

	title := a.generateTitle(userText, asstText, titleModel)

	a.mu.Lock()
	a.session.Title = title
	a.mu.Unlock()

	if err := a.store.UpdateSessionTitle(a.session.ID, title); err != nil {
		a.errorf("agent: update session title: %v", err)
	}

	onEvent(Event{Kind: EventToolDone, ToolUseID: "internal_title", ToolName: "generate_title", ToolResult: title + " (model: " + titleModel + ")"})
	onEvent(Event{Kind: EventTitled, NewTitle: title, ModelUsed: titleModel})
}

// generateTitle produces a session title. When titleModel is set and a
// provider is available, it asks the LLM for a short title. Otherwise it
// truncates the user message.
func (a *Service) generateTitle(userText, asstText, titleModel string) string {
	if titleModel != "" && a.prov != nil {
		title := a.llmTitle(userText, asstText, titleModel)
		if title != "" {
			return title
		}
	}
	// Fallback: truncate the first user message.
	title := userText
	if len(title) > 50 {
		title = title[:50] + "..."
	}
	return strings.Join(strings.Fields(title), " ")
}

// llmTitle calls a cheap model to generate a concise session title.
func (a *Service) llmTitle(userText, asstText, titleModel string) string {
	prompt := fmt.Sprintf("Generate a short title (max 50 chars) for this conversation. Return ONLY the title, no quotes or punctuation wrapping.\n\nUser: %s\n\nAssistant: %s", userText, asstText)
	if len(prompt) > 2000 {
		prompt = prompt[:2000]
	}

	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: prompt},
	}
	system := "You generate concise session titles. Return only the title text, nothing else. Maximum 50 characters."

	blocks, _, _, err := a.prov.StreamMessage(a.runCtx, a.apiKey, titleModel, msgs, nil, system, provider.StreamCallbacks{})
	if err != nil {
		return ""
	}

	var title string
	for _, b := range blocks {
		if b.Type == "text" {
			title += b.Text
		}
	}
	title = strings.TrimSpace(title)
	if len(title) > 60 {
		title = title[:60]
	}
	if title == "" {
		return ""
	}
	return title
}
