// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// Cancel signals the running Submit loop to stop at the next safe point
// and cancels any in-progress tool execution (e.g. bash commands).
func (a *Service) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.canceled = true
	if a.cancelFunc != nil {
		a.cancelFunc()
	}
}

// Resume loads messages from the database for the current session.
// If a compaction record exists, it loads the summary as synthetic messages
// plus the tail messages after the cutoff point.
func (a *Service) Resume() error {
	if a.store == nil {
		return fmt.Errorf("no store available")
	}
	if a.session == nil {
		return fmt.Errorf("no session available")
	}

	// Check for persisted compaction first.
	summary, _, cutoff, compErr := a.store.LatestCompaction(a.session.ID)
	if compErr == nil && cutoff > 0 {
		// Load compacted state: summary + tail messages.
		tail, err := a.store.GetMessagesAfterSequence(a.session.ID, cutoff)
		if err != nil {
			return fmt.Errorf("loading tail messages: %w", err)
		}
		a.assignLoadedSequences(tail)
		content := summary
		if !strings.HasPrefix(content, "[") {
			content = previousSummaryHeading + "\n\n" + content
		}
		var msgs []domain.TranscriptMessage
		msgs = append(msgs,
			domain.TranscriptMessage{Role: "user", Content: content},
			domain.TranscriptMessage{Role: "assistant", Content: "Understood. I'll continue with the context available."},
		)
		msgs = append(msgs, tail...)
		a.mu.Lock()
		a.messages = msgs
		a.tier1Applied = false
		a.titled = true
		a.mu.Unlock()
		return nil
	}

	// No compaction -load all messages.
	msgs, err := a.store.GetMessages(a.session.ID)
	if err != nil {
		return fmt.Errorf("loading messages: %w", err)
	}
	a.assignLoadedSequences(msgs)
	a.mu.Lock()
	a.messages = msgs
	a.tier1Applied = false
	a.titled = len(msgs) > 0
	a.mu.Unlock()
	return nil
}

// SetModel changes the active model.
func (a *Service) SetModel(label, id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelLabel = label
	a.modelID = id
	if a.store != nil && a.session != nil {
		if err := a.store.UpdateSessionModel(a.session.ID, id); err != nil {
			a.errorf("agent: update session model: %v", err)
		}
	}
}

// SetProvider changes the active provider and API key.
func (a *Service) SetProvider(prov provider.Provider, apiKey string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prov = prov
	a.apiKey = apiKey
	if ap, ok := prov.(*provider.AnthropicProvider); ok && a.thinkingBudget > 0 {
		ap.SetThinkingBudget(a.thinkingBudget)
	}
}

// SetThinkingBudget configures Anthropic extended thinking for this agent.
// Setting 0 disables it. Propagates to the active Anthropic provider when one
// is configured.
func (a *Service) SetThinkingBudget(n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.thinkingBudget = n
	if ap, ok := a.prov.(*provider.AnthropicProvider); ok {
		ap.SetThinkingBudget(n)
	}
}

// HasProvider reports whether a provider is configured on this agent.
func (a *Service) HasProvider() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.prov != nil
}

// Messages returns a copy of the current message history.
func (a *Service) Messages() []domain.TranscriptMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]domain.TranscriptMessage, len(a.messages))
	copy(out, a.messages)
	return out
}

// NewSession creates a new session and resets conversation state.
func (a *Service) NewSession(projectPath string) error {
	if a.store == nil {
		return fmt.Errorf("no store available")
	}
	sess, err := a.store.CreateSession(projectPath, a.modelID)
	if err != nil {
		return fmt.Errorf("creating session: %w", err)
	}
	a.mu.Lock()
	a.session = sess
	a.messages = nil
	a.inputTokens = 0
	a.outputTokens = 0
	a.lastInputTokens = 0
	a.titled = false
	a.userRenamed = false
	a.agentLoopCount = 0
	a.checkpoints = nil
	a.redoStack = nil
	a.checkpointNumber = 0
	a.mu.Unlock()
	return nil
}

// Session returns the current session.
func (a *Service) Session() *domain.Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.session
}
