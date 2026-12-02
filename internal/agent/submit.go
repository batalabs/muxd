// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

// Submit sends a user message and runs the full agent loop synchronously.
// The caller should wrap this in a goroutine. Events are delivered via onEvent.
// Submit blocks until the turn is complete or canceled.
func (a *Service) Submit(userText string, onEvent EventFunc) {
	a.SubmitContext(a.defaultContext(), userText, onEvent)
}

// SubmitContext is like Submit but runs the turn under ctx: canceling ctx
// stops the turn as Cancel does.
func (a *Service) SubmitContext(ctx context.Context, userText string, onEvent EventFunc) {
	userMsg := domain.TranscriptMessage{Role: "user", Content: userText}
	a.submitMessage(ctx, userMsg, onEvent)
}

// SubmitBlocks sends a user message with structured content blocks (e.g. images + text).
func (a *Service) SubmitBlocks(blocks []domain.ContentBlock, onEvent EventFunc) {
	a.SubmitBlocksContext(a.defaultContext(), blocks, onEvent)
}

// SubmitBlocksContext is like SubmitBlocks but runs the turn under ctx.
func (a *Service) SubmitBlocksContext(ctx context.Context, blocks []domain.ContentBlock, onEvent EventFunc) {
	userMsg := domain.TranscriptMessage{Role: "user", Blocks: blocks}
	userMsg.Content = userMsg.TextContent()
	a.submitMessage(ctx, userMsg, onEvent)
}

// defaultContext returns the context Submit runs under: the parent's run
// context for a sub-agent, so canceling the parent stops it, otherwise
// context.Background().
func (a *Service) defaultContext() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.parentCtx != nil {
		return a.parentCtx
	}
	return context.Background()
}

// submitMessage is the shared implementation for Submit and SubmitBlocks.
// It runs one user turn: it persists the message, then calls the model and
// runs the requested tools until the model ends the turn, the run is
// canceled, or a limit or error stops it.
func (a *Service) submitMessage(parent context.Context, userMsg domain.TranscriptMessage, onEvent EventFunc) {
	if parent.Err() != nil {
		return
	}
	a.stopPreviousRun()
	ctx, cancel, ok := a.beginRun(parent)
	if !ok {
		return
	}
	turn := &turnState{cancel: cancel}
	defer a.endRun(turn)

	a.appendMessage(a.persistMessage(userMsg, 0))
	a.compactIfNeeded(onEvent)

	cwd := a.turnCwd()
	for a.runIteration(ctx, turn, cwd, onEvent) {
	}
}

// stopPreviousRun cancels a turn still running from an earlier Submit and
// waits up to 5 seconds for it to finish before the new turn starts.
func (a *Service) stopPreviousRun() {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		return
	}
	a.debugf("submit: canceling previous run to start new message")
	a.canceled = true
	if a.cancelFunc != nil {
		a.cancelFunc()
	}
	a.mu.Unlock()

	// The previous run checks its context in the loop.
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.mu.Lock()
		if !a.running || time.Now().After(deadline) {
			if a.running {
				a.warnf("submit: previous run did not stop within 5s, forcing start")
			}
			a.running = false
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
}

// beginRun marks the agent running and returns the turn's context, derived
// from parent, with its cancel func. It returns ok=false when parent is
// already done.
func (a *Service) beginRun(parent context.Context) (context.Context, context.CancelFunc, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = true
	a.canceled = false
	a.agentLoopCount = 0
	a.emptyResponseCount = 0
	if parent.Err() != nil {
		a.running = false
		return nil, nil, false
	}
	ctx, cancelCtx := context.WithCancel(parent)
	a.cancelFunc = cancelCtx
	a.runCtx = ctx
	return ctx, cancelCtx, true
}

// endRun cancels the turn's context, records the turn's worktree change for
// undo, and marks the agent idle.
func (a *Service) endRun(turn *turnState) {
	turn.cancel()
	if turn.before.Tree != "" {
		a.recordWorktreeChange(turn.repoRoot, turn.before, turn.generated)
	}
	a.mu.Lock()
	a.running = false
	a.cancelFunc = nil
	a.mu.Unlock()
}

// turnCwd returns the working directory used in the system prompt. A Getwd
// failure leaves it empty, which is a valid fallback.
func (a *Service) turnCwd() string {
	if a.Cwd != "" {
		return a.Cwd
	}
	cwd, _ := tools.Getwd() //nolint:errcheck // fallback to empty string
	return cwd
}

// appendMessage adds msg to the in-memory history.
func (a *Service) appendMessage(msg domain.TranscriptMessage) {
	a.mu.Lock()
	a.messages = append(a.messages, msg)
	a.mu.Unlock()
}

// turnLimitErr returns an error when the tokens used so far in this turn
// exceed the worker token or cost caps. The caller must hold a.mu.
func (a *Service) turnLimitErr(turn provider.Usage) error {
	turnIn, turnOut := turn.InputTokens, turn.OutputTokens
	if a.maxTokensPerTurn > 0 && turnIn+turnOut > a.maxTokensPerTurn {
		return fmt.Errorf("worker token limit exceeded (%d tokens used, limit: %d)", turnIn+turnOut, a.maxTokensPerTurn)
	}
	if a.maxCostPerTurn > 0 {
		if cost := provider.ModelCostUsage(a.modelID, turn); cost > a.maxCostPerTurn {
			return fmt.Errorf("worker cost limit exceeded ($%.4f used, limit: $%.2f)", cost, a.maxCostPerTurn)
		}
	}
	return nil
}

// stripImageBlocks removes image content blocks from all messages in the history.
// Text content from image messages is preserved. This allows the conversation
// to continue after an image-related error.
func stripImageBlocks(msgs []domain.TranscriptMessage) []domain.TranscriptMessage {
	out := make([]domain.TranscriptMessage, len(msgs))
	for i, m := range msgs {
		if len(m.Blocks) == 0 {
			out[i] = m
			continue
		}
		var kept []domain.ContentBlock
		for _, b := range m.Blocks {
			if b.Type != "image" {
				kept = append(kept, b)
			}
		}
		cp := m
		cp.Blocks = kept
		// If all blocks were images, replace with a text note.
		if len(kept) == 0 && cp.Content == "" {
			cp.Content = "[image removed — not supported by this model]"
		}
		out[i] = cp
	}
	return out
}
