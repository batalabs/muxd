// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/checkpoint"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

// turnState is what one user turn carries across loop iterations.
type turnState struct {
	cancel context.CancelFunc
	// usage sums this turn's provider usage for the per-turn caps.
	usage provider.Usage

	// Worktree snapshot taken before the turn's first tool batch, recorded
	// as a checkpoint when the turn ends.
	checkpointAttempted bool
	before              checkpoint.Worktree
	repoRoot            string
	generated           map[string]bool
}

// iteration is the input of one model call, gathered under the lock.
type iteration struct {
	loopCount int
	messages  []domain.TranscriptMessage
	disabled  map[string]bool
	mcpMgr    *mcp.Manager
	toolCtx   *tools.ToolContext
}

// runIteration makes one model call and runs the tools it asks for. It
// returns true when the loop should call the model again.
func (a *Service) runIteration(ctx context.Context, turn *turnState, cwd string, onEvent EventFunc) bool {
	it, ok := a.prepareIteration(ctx, cwd)
	if !ok {
		return false
	}
	if err := a.loopLimitErr(it.loopCount); err != nil {
		onEvent(Event{Kind: EventError, Err: err})
		return false
	}
	it.toolCtx.PipelineProgress = pipelineProgressEmitter(onEvent)

	toolSpecs, system := a.buildTurnRequest(cwd, it.disabled, it.mcpMgr, it.toolCtx)
	blocks, stopReason, usage, err := a.callProviderWithRetry(
		ctx, it.messages, toolSpecs, system,
		func(delta string) {
			onEvent(Event{Kind: EventDelta, DeltaText: delta})
		},
		func(delta string) {
			onEvent(Event{Kind: EventThinkingDelta, ThinkingText: delta})
		},
		onEvent,
	)
	if err != nil {
		a.handleProviderError(err, stopReason, usage, onEvent)
		return false
	}

	asstMsg, ok := a.recordResponse(turn, it.loopCount, blocks, stopReason, usage, onEvent)
	if !ok {
		return false
	}
	a.titleAfterFirstExchange(asstMsg, onEvent)
	emitStreamDone(blocks, stopReason, usage, onEvent)

	if stopReason != "tool_use" {
		a.finishTurn(stopReason, onEvent)
		return false
	}

	a.captureCheckpoint(turn)
	toolResults, ok := a.executeToolBatch(ctx, toolUseBlocks(blocks), it.toolCtx, cwd, onEvent)
	if !ok {
		return false
	}
	a.appendMessage(a.persistMessage(domain.TranscriptMessage{Role: "user", Blocks: toolResults}, 0))
	a.compactIfNeeded(onEvent)
	return true
}

// prepareIteration counts the iteration and snapshots the history and tool
// settings for the next model call, repairing dangling tool_use messages in
// the history first. Building the ToolContext each iteration picks up
// hot-reloaded config. It returns ok=false when the run was canceled.
func (a *Service) prepareIteration(ctx context.Context, cwd string) (iteration, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.canceled {
		return iteration{}, false
	}
	a.agentLoopCount++
	it := iteration{loopCount: a.agentLoopCount}
	it.messages = make([]domain.TranscriptMessage, len(a.messages))
	copy(it.messages, a.messages)

	it.disabled = make(map[string]bool, len(a.disabledTools))
	for k, v := range a.disabledTools {
		it.disabled[k] = v
	}
	it.mcpMgr = a.mcpManager
	it.toolCtx = a.newToolContext(ctx, cwd, it.disabled, it.mcpMgr)
	if repaired, changed := repairDanglingToolUseMessages(it.messages); changed {
		a.messages = make([]domain.TranscriptMessage, len(repaired))
		copy(a.messages, repaired)
		it.messages = repaired
	}
	return it, true
}

// loopLimitErr returns an error once loopCount passes the iteration limit.
func (a *Service) loopLimitErr(loopCount int) error {
	limit := LoopLimit
	if a.maxIterations > 0 && a.maxIterations < limit {
		limit = a.maxIterations
	}
	if loopCount > limit {
		return fmt.Errorf("agent loop limit exceeded (%d iterations, limit: %d)", loopCount, limit)
	}
	return nil
}

// handleProviderError reports a failed model call and records it in the
// history as an assistant message. An image error also strips images from
// the history so later messages can proceed.
func (a *Service) handleProviderError(err error, stopReason string, usage provider.Usage, onEvent EventFunc) {
	a.errorf("API error: model=%s stop=%s in=%d out=%d err=%v", a.modelID, stopReason, usage.InputTokens, usage.OutputTokens, err)
	onEvent(Event{Kind: EventError, Err: err})

	if strings.Contains(err.Error(), "may not support images") {
		a.mu.Lock()
		a.messages = stripImageBlocks(a.messages)
		a.mu.Unlock()
		a.warnf("agent: stripped image blocks from history after image error")
	}
	a.appendMessage(a.persistMessage(domain.TranscriptMessage{Role: "assistant", Content: "Error: " + err.Error()}, 0))
}

// recordResponse updates token accounting, enforces the per-turn caps and
// the empty-response limit, and appends and persists the assistant message.
// It returns ok=false when a cap or limit ended the turn.
func (a *Service) recordResponse(turn *turnState, loopCount int, blocks []domain.ContentBlock, stopReason string, usage provider.Usage, onEvent EventFunc) (domain.TranscriptMessage, bool) {
	a.mu.Lock()
	a.inputTokens += usage.InputTokens
	a.outputTokens += usage.OutputTokens
	turn.usage.InputTokens += usage.InputTokens
	turn.usage.OutputTokens += usage.OutputTokens
	turn.usage.CacheCreationInputTokens += usage.CacheCreationInputTokens
	turn.usage.CacheReadInputTokens += usage.CacheReadInputTokens
	a.trackContextSize(usage, stopReason)

	if err := a.turnLimitErr(turn.usage); err != nil {
		a.mu.Unlock()
		onEvent(Event{Kind: EventError, Err: err})
		return domain.TranscriptMessage{}, false
	}

	asstMsg, err := a.assistantMessage(blocks, stopReason, usage, loopCount)
	inTotal, outTotal := a.inputTokens, a.outputTokens
	a.mu.Unlock()
	if err != nil {
		onEvent(Event{Kind: EventError, Err: err})
		return domain.TranscriptMessage{}, false
	}

	asstMsg = a.persistMessage(asstMsg, usage.OutputTokens)
	a.appendMessage(asstMsg)
	if a.store != nil && a.session != nil {
		if err := a.store.UpdateSessionTokens(a.session.ID, inTotal, outTotal); err != nil {
			a.errorf("agent: update session tokens: %v", err)
		}
	}
	return asstMsg, true
}

// trackContextSize records the last call's input size for compaction. A
// request rejected with zero tokens (model_context_window_exceeded) keeps
// the last known size and is forced over the threshold, so compaction runs
// instead of every later call failing the same way. The caller holds a.mu.
func (a *Service) trackContextSize(usage provider.Usage, stopReason string) {
	if usage.InputTokens > 0 {
		a.lastInputTokens = usage.InputTokens
	} else if stopReason == "model_context_window_exceeded" {
		cw := contextWindowFor(provider.PricingMap, a.modelID)
		a.lastInputTokens = cw
		a.warnf("context_exceeded: forcing lastInputTokens=%d to trigger compaction (msgs=%d)", cw, len(a.messages))
	}
}

// assistantMessage builds the assistant message for a response. An empty
// response becomes an explanatory message, and too many in a row return an
// error. The caller holds a.mu.
func (a *Service) assistantMessage(blocks []domain.ContentBlock, stopReason string, usage provider.Usage, loopCount int) (domain.TranscriptMessage, error) {
	if len(blocks) > 0 {
		a.emptyResponseCount = 0
		msg := domain.TranscriptMessage{Role: "assistant", Blocks: blocks}
		msg.Content = msg.TextContent()
		return msg, nil
	}
	a.emptyResponseCount++
	a.warnf("empty_response: model=%s loop=%d count=%d in=%d out=%d msgs=%d stop=%s",
		a.modelID, loopCount, a.emptyResponseCount, usage.InputTokens, usage.OutputTokens, len(a.messages), stopReason)
	if a.emptyResponseCount >= maxEmptyResponses {
		return domain.TranscriptMessage{}, fmt.Errorf("model returned %d consecutive empty responses. Your context may be too large. Try /compact to compress history, /clear to start fresh, or /resume to restore a previous session after a restart", a.emptyResponseCount)
	}
	return domain.TranscriptMessage{Role: "assistant", Content: "I could not generate a text response. The model returned an empty response (this may be a temporary issue or a context size problem). Try /compact to compress history or send your message again."}, nil
}

// titleAfterFirstExchange generates the session title after the first
// complete user→assistant exchange (audit F-080).
func (a *Service) titleAfterFirstExchange(asstMsg domain.TranscriptMessage, onEvent EventFunc) {
	a.mu.Lock()
	shouldTitle := false
	if !a.titled && a.store != nil && a.session != nil {
		for _, m := range a.messages {
			if m.Role == "user" && m.Content != "" && !m.HasBlocks() {
				shouldTitle = true
				a.titled = true
				break
			}
		}
	}
	a.mu.Unlock()

	if shouldTitle {
		a.generateAndSetTitle(asstMsg.TextContent(), onEvent)
	}
}

// emitStreamDone reports a finished model response, preceded by
// EventCompacted when the response carries a server-side compaction block.
func emitStreamDone(blocks []domain.ContentBlock, stopReason string, usage provider.Usage, onEvent EventFunc) {
	for _, b := range blocks {
		if b.Type == "compaction" {
			onEvent(Event{Kind: EventCompacted})
			break
		}
	}
	onEvent(Event{
		Kind:                     EventStreamDone,
		Blocks:                   blocks,
		StopReason:               stopReason,
		InputTokens:              usage.InputTokens,
		OutputTokens:             usage.OutputTokens,
		CacheCreationInputTokens: usage.CacheCreationInputTokens,
		CacheReadInputTokens:     usage.CacheReadInputTokens,
	})
}

// finishTurn reports the end of the turn and refreshes the context doc in
// the background.
func (a *Service) finishTurn(stopReason string, onEvent EventFunc) {
	onEvent(Event{Kind: EventTurnDone, StopReason: stopReason})
	a.mu.Lock()
	recentMsgs := make([]domain.TranscriptMessage, len(a.messages))
	copy(recentMsgs, a.messages)
	cdPath := a.contextDocPath
	a.mu.Unlock()
	if cdPath != "" {
		go a.updateContextDoc(recentMsgs)
	}
}

// captureCheckpoint snapshots the git worktree before the turn's first tool
// batch so the turn can be undone. Files the agent generated in earlier
// turns are passed along so they are tracked as generated.
func (a *Service) captureCheckpoint(turn *turnState) {
	if turn.checkpointAttempted {
		return
	}
	turn.checkpointAttempted = true
	a.mu.Lock()
	if a.gitAvailable && a.session != nil {
		turn.repoRoot = a.gitRepoRoot
		turn.generated = make(map[string]bool)
		for _, change := range a.checkpoints {
			for _, name := range change.Created {
				turn.generated[name] = true
			}
		}
	}
	a.mu.Unlock()
	if turn.repoRoot == "" {
		return
	}
	before, err := checkpoint.CaptureWorktree(turn.repoRoot, nil, turn.generated)
	if err != nil {
		a.errorf("agent: capture checkpoint: %v", err)
	}
	turn.before = before
}

// toolUseBlocks returns the tool_use blocks of a response, in order.
func toolUseBlocks(blocks []domain.ContentBlock) []domain.ContentBlock {
	var out []domain.ContentBlock
	for _, b := range blocks {
		if b.Type == "tool_use" {
			out = append(out, b)
		}
	}
	return out
}
