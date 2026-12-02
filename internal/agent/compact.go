// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

const (
	// defaultContextWindow is the fallback context window size in tokens when
	// the model is not found in the pricing map or has a zero context window.
	defaultContextWindow = 128_000
)

// compactSummaryPrompt is the system prompt used when generating a structured
// compaction summary with an LLM. It guides the model to produce a summary
// that captures decisions, files, and the current plan so that the agent can
// continue work using only the summary and the most recent messages.
const compactSummaryPrompt = `You are summarizing a coding conversation. This summary will replace the conversation history. The agent must be able to continue the current task using only this summary and the most recent messages.

Produce a structured summary with these sections:

## Decisions made
What was agreed and why. Include specific technical choices so they are not revisited.

## Files changed
Every file path that was created, modified, or deleted, and a one-line description of what changed.

## Current plan
What is being worked on right now and what comes next.

## Key constraints
User preferences, patterns to follow, things to avoid.

## Errors encountered
What went wrong and how it was resolved. Include error messages if they might recur.

Be specific. Use exact file paths, function names, and variable names. Maximum 600 words.`

// contextWindowFor returns the model's context window in tokens.
// Falls back to defaultContextWindow if the model is unknown or has a zero value.
func contextWindowFor(pricing map[string]domain.ModelPricing, model string) int {
	if p, ok := pricing[model]; ok && p.ContextWindow > 0 {
		return p.ContextWindow
	}
	return defaultContextWindow
}

// compactionThresholds returns Tier 1 and Tier 3 token thresholds derived from
// the model's context window and the user's configured percentages.
// Falls back to 0.65 / 0.85 defaults when the configured values are zero.
func compactionThresholds(prefs config.Preferences, contextWindow int) (tier1, tier3 int) {
	t1 := prefs.Tier1Percent
	if t1 <= 0 {
		t1 = 0.65
	}
	t3 := prefs.Tier3Percent
	if t3 <= 0 {
		t3 = 0.85
	}
	return int(float64(contextWindow) * t1), int(float64(contextWindow) * t3)
}

// estimateMessageTokens approximates the token count for a message using the
// standard 4-chars-per-token heuristic. All block types (text, tool_use,
// tool_result) are included so tool-heavy sessions are not underestimated.
func estimateMessageTokens(msg domain.TranscriptMessage) int {
	if !msg.HasBlocks() {
		return len(msg.Content) / 4
	}
	total := 0
	for _, b := range msg.Blocks {
		total += len(b.Text) / 4
		total += len(b.ToolResult) / 4
		for _, v := range b.ToolInput {
			total += len(fmt.Sprintf("%v", v)) / 4
		}
	}
	return total
}

// tailStartByTokenBudget returns the index of the first message to include in
// the compaction tail, walking backward until the accumulated token estimate
// meets or exceeds tokenBudget. A zero budget returns the index of the last
// message only.
func tailStartByTokenBudget(msgs []domain.TranscriptMessage, tokenBudget int) int {
	if len(msgs) == 0 {
		return 0
	}
	if tokenBudget <= 0 {
		return len(msgs) - 1
	}
	accumulated := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		accumulated += estimateMessageTokens(msgs[i])
		if accumulated >= tokenBudget {
			return i + 1
		}
	}
	return 0
}

// CompactResult holds the output of a CompactMessages call.
type CompactResult struct {
	Messages   []domain.TranscriptMessage // compacted list (head + placeholder + tail)
	Dropped    []domain.TranscriptMessage // removed middle section
	Tail       []domain.TranscriptMessage // kept recent messages, after the placeholder
	DidCompact bool
}

// previousSummaryHeading starts the summary a resumed session begins with.
const previousSummaryHeading = "[Previous conversation summary]"

// isCompactionSummary reports whether msg is a summary or placeholder left by
// an earlier compaction rather than something the user wrote.
func isCompactionSummary(msg domain.TranscriptMessage) bool {
	if msg.Role != "user" {
		return false
	}
	c := msg.Content
	return strings.HasPrefix(c, previousSummaryHeading) ||
		(strings.HasPrefix(c, "[") && (strings.Contains(c, "earlier messages compacted to save context]") ||
			strings.Contains(c, "earlier messages were compacted")))
}

// headLength returns how many leading messages compaction keeps verbatim: the
// first user and assistant exchange. A resumed session starts with the summary
// of an earlier compaction instead; that pair is not kept but summarized again
// with the rest, so its content carries into the new summary.
func headLength(msgs []domain.TranscriptMessage) int {
	if len(msgs) > 0 && isCompactionSummary(msgs[0]) {
		return 0
	}
	for i, m := range msgs {
		if m.Role == "assistant" {
			return i + 1
		}
	}
	return 1
}

// CompactMessages trims the middle of a conversation to fit within token
// limits. It keeps the first user+assistant exchange and the last 20 messages,
// inserting a synthetic notice in between.
// The Dropped field contains the removed messages for summarization.
func CompactMessages(msgs []domain.TranscriptMessage) CompactResult {
	if len(msgs) <= 20+2 {
		return CompactResult{Messages: msgs}
	}

	headEnd := headLength(msgs)
	head := msgs[:headEnd]

	// Determine tail start -- ensure it begins on a "user" message so the
	// API sees proper alternation.
	tailStart := len(msgs) - 20
	if tailStart <= headEnd {
		return CompactResult{Messages: msgs}
	}
	for tailStart < len(msgs) && msgs[tailStart].Role != "user" {
		tailStart++
	}
	if tailStart >= len(msgs) {
		return CompactResult{Messages: msgs}
	}
	tail := msgs[tailStart:]

	droppedMsgs := make([]domain.TranscriptMessage, tailStart-headEnd)
	copy(droppedMsgs, msgs[headEnd:tailStart])

	droppedCount := len(droppedMsgs)
	notice := fmt.Sprintf("[%d earlier messages compacted to save context]", droppedCount)

	compacted := make([]domain.TranscriptMessage, 0, len(head)+2+len(tail))
	compacted = append(compacted, head...)
	compacted = append(compacted,
		domain.TranscriptMessage{Role: "user", Content: notice},
		domain.TranscriptMessage{Role: "assistant", Content: "Understood. I'll continue with the context available."},
	)
	compacted = append(compacted, tail...)
	return CompactResult{
		Messages:   compacted,
		Dropped:    droppedMsgs,
		Tail:       tail,
		DidCompact: true,
	}
}

// compactMessagesWithTailStart trims the middle of a conversation using a
// pre-computed tailStart index (from tailStartByTokenBudget). When tailStart
// is 0, the token budget covers all messages — nothing needs compacting and
// the original slice is returned unchanged. The tail must begin on a "user"
// message for proper API message alternation.
func compactMessagesWithTailStart(msgs []domain.TranscriptMessage, tailStart int) CompactResult {
	headEnd := headLength(msgs)

	// If tailStart is 0, the token budget covers all messages — nothing to compact.
	if tailStart == 0 {
		return CompactResult{Messages: msgs}
	}

	// Ensure tailStart begins on a "user" message.
	for tailStart < len(msgs) && msgs[tailStart].Role != "user" {
		tailStart++
	}
	if tailStart <= headEnd || tailStart >= len(msgs) {
		return CompactResult{Messages: msgs}
	}

	head := msgs[:headEnd]
	tail := msgs[tailStart:]

	droppedMsgs := make([]domain.TranscriptMessage, tailStart-headEnd)
	copy(droppedMsgs, msgs[headEnd:tailStart])

	droppedCount := len(droppedMsgs)
	notice := fmt.Sprintf("[%d earlier messages compacted to save context]", droppedCount)

	compacted := make([]domain.TranscriptMessage, 0, len(head)+2+len(tail))
	compacted = append(compacted, head...)
	compacted = append(compacted,
		domain.TranscriptMessage{Role: "user", Content: notice},
		domain.TranscriptMessage{Role: "assistant", Content: "Understood. I'll continue with the context available."},
	)
	compacted = append(compacted, tail...)
	return CompactResult{
		Messages:   compacted,
		Dropped:    droppedMsgs,
		Tail:       tail,
		DidCompact: true,
	}
}

// compactIfNeeded applies tiered context compression when input tokens exceed
// configured thresholds derived from the model's context window. The tiers are:
//
//   - Tier 1 (>tier1% of context window): compress tool results in older messages (no LLM call).
//   - Tier 3 (>tier3% of context window): full LLM summarization — drops middle, generates summary.
//
// Tier 1 fires at most once before Tier 3 resets the flag for a fresh cycle.
func (a *Service) compactIfNeeded(onEvent EventFunc) {
	a.mu.Lock()
	inputTokens := a.lastInputTokens

	cw := contextWindowFor(provider.PricingMap, a.modelID)
	tier1, tier3 := compactionThresholds(a.prefs, cw)

	tailPercent := a.prefs.TailTokenPercent
	if tailPercent <= 0 {
		tailPercent = 0.30
	}
	tailBudget := int(float64(cw) * tailPercent)

	// ── Tier 1: tool result compression ──────────────────────────────────
	if inputTokens > tier1 && !a.tier1Applied {
		tailStart := tailStartByTokenBudget(a.messages, tailBudget)
		a.messages = compressTier1(a.messages, tailStart)
		a.tier1Applied = true
		a.mu.Unlock()
		onEvent(Event{Kind: EventCompacted, ModelUsed: "tier1"})
		return
	}

	// ── Tier 3: full LLM summarization ───────────────────────────────────
	if inputTokens <= tier3 {
		a.mu.Unlock()
		return
	}

	// Reset tier flags so tier 1 can fire again after this full recompaction.
	a.tier1Applied = false

	tailStart := tailStartByTokenBudget(a.messages, tailBudget)
	result := compactMessagesWithTailStart(a.messages, tailStart)
	if !result.DidCompact {
		// Token estimation may have underestimated (e.g. older messages with no
		// blocks). Fall back to keeping only the last 30 messages so a session
		// stuck in a context_exceeded spiral can recover.
		if len(a.messages) > 30 {
			a.warnf("compaction: estimate returned tailStart=0, forcing hard truncation to last 30 messages")
			result = compactMessagesWithTailStart(a.messages, len(a.messages)-30)
		}
		if !result.DidCompact {
			a.mu.Unlock()
			return
		}
	}

	a.messages = result.Messages
	a.lastInputTokens = 0
	droppedCount := len(result.Dropped)
	sumModel := a.summarizationModel()
	a.mu.Unlock()

	onEvent(Event{Kind: EventToolStart, ToolUseID: "internal_compact", ToolName: "compact_context"})

	// Generate LLM summary of dropped messages (unlocked — makes API call).
	summary := a.generateCompactionSummary(result.Dropped)

	// Replace the placeholder user message with the real summary.
	a.mu.Lock()
	for i := range a.messages {
		if strings.Contains(a.messages[i].Content, "compacted to save context") {
			a.messages[i].Content = summary
			break
		}
	}
	a.mu.Unlock()

	a.persistCompaction(summary, result.Dropped, result.Tail)
	onEvent(Event{Kind: EventToolDone, ToolUseID: "internal_compact", ToolName: "compact_context", ToolResult: fmt.Sprintf("Compacted %d messages (model: %s)", droppedCount, sumModel)})
	onEvent(Event{Kind: EventCompacted, ModelUsed: sumModel})
}

// persistCompaction saves the current compaction state to the database and
// auto-writes muxd:context:* keys to project memory for cross-session durability.
// The stored cutoff comes from the store sequences carried by the messages
// (see compactionCutoff), so GetMessagesAfterSequence(cutoff) on resume
// returns exactly the persisted tail even when the dropped range holds
// synthetic messages from an earlier compaction.
func (a *Service) persistCompaction(summary string, dropped, tail []domain.TranscriptMessage) {
	if a.store == nil || a.session == nil {
		return
	}
	if len(dropped) == 0 {
		// Nothing was dropped; no compaction record needed.
		return
	}
	cutoff := compactionCutoff(dropped, tail)
	if cutoff <= 0 {
		a.warnf("agent: compaction not saved: no persisted messages to cut at")
		return
	}
	if err := a.store.SaveCompaction(a.session.ID, summary, "json", cutoff); err != nil {
		a.errorf("agent: save compaction: %v", err)
	}

	// Auto-write muxd:context:* keys for cross-session durability.
	if a.contextDocPath != "" && a.Cwd != "" {
		if doc, err := loadContextDoc(a.contextDocPath); err == nil {
			filePaths := make([]string, len(doc.ActiveFiles))
			for i, f := range doc.ActiveFiles {
				filePaths[i] = f.Path
			}
			if err := tools.WriteContextKeys(a.Cwd, a.session.ID, doc.Goal, filePaths, doc.Decisions); err != nil {
				a.errorf("agent: write context keys: %v", err)
			}
		}
	}
}

// compressTier1 copies msgs and, for messages before tailStart, replaces any
// tool_result block whose content exceeds 200 chars with a one-line summary
// produced by summarizeToolResult. Messages at or after tailStart are copied
// unchanged. The original slice is never mutated.
func compressTier1(msgs []domain.TranscriptMessage, tailStart int) []domain.TranscriptMessage {
	out := make([]domain.TranscriptMessage, len(msgs))
	copy(out, msgs)
	for i := range out {
		if i >= tailStart {
			break
		}
		if !out[i].HasBlocks() {
			continue
		}
		// Copy the blocks slice before mutating.
		newBlocks := make([]domain.ContentBlock, len(out[i].Blocks))
		copy(newBlocks, out[i].Blocks)
		for j, block := range newBlocks {
			if block.Type == "tool_result" && len(block.ToolResult) > 200 {
				newBlocks[j].ToolResult = summarizeToolResult(block.ToolName, block.ToolResult)
			}
		}
		out[i].Blocks = newBlocks
	}
	return out
}

// updateContextDoc calls the LLM to extract current context from recent
// messages and saves the result to the context doc path.
// It runs best-effort: all errors are silently ignored.
func (a *Service) updateContextDoc(messages []domain.TranscriptMessage) {
	a.mu.Lock()
	cdPath := a.contextDocPath
	runCtx := a.runCtx
	apiKey := a.apiKey
	a.mu.Unlock()

	if cdPath == "" {
		return
	}
	if a.prov == nil {
		return
	}

	sumModel := a.summarizationModel()

	respBlocks, _, _, err := a.prov.StreamMessage(
		runCtx, apiKey, sumModel, messages, nil, contextDocUpdatePrompt, provider.StreamCallbacks{},
	)
	if err != nil {
		return // best-effort
	}

	var respText string
	for _, b := range respBlocks {
		if b.Type == "text" {
			respText += b.Text
		}
	}
	respText = strings.TrimSpace(respText)
	if respText == "" {
		return
	}

	var doc ContextDoc
	if err := json.Unmarshal([]byte(respText), &doc); err != nil {
		return // best-effort: response was not valid JSON
	}

	_ = saveContextDoc(cdPath, doc) // best-effort
}
