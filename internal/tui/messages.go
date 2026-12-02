// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
)

// StreamDeltaMsg carries a streaming text delta from the daemon.
type StreamDeltaMsg struct {
	Text string
}

// ThinkingDeltaMsg carries a streaming reasoning/thinking text chunk.
type ThinkingDeltaMsg struct {
	Text string
}

// StreamDoneMsg signals that one API call finished.
type StreamDoneMsg struct {
	InputTokens              int
	OutputTokens             int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
	StopReason               string
	Err                      error
}

// ScrollbackDoneMsg signals that a scrollback print completed (legacy, unused).
type ScrollbackDoneMsg struct{}

// AppendViewMsg adds rendered text to the view message buffer.
// If Raw is set, the block can be re-rendered on resize.
type AppendViewMsg struct {
	Text string
	Raw  any // optional: raw source for re-rendering on resize
}

// BatchViewMsg adds multiple rendered text blocks to the view buffer at once.
type BatchViewMsg struct {
	Lines []string
}

// ToolStatusMsg is sent when a tool starts executing on the server.
type ToolStatusMsg struct {
	Name   string
	Status string
	Input  map[string]any
}

// ToolResultMsg is sent when a tool finishes executing on the server.
type ToolResultMsg struct {
	Name    string
	Result  string
	IsError bool
}

// TurnDoneMsg signals that the full agent turn is complete (server-driven).
type TurnDoneMsg struct {
	StopReason string
}

// MCPToolsMsg delivers MCP tool names fetched from the daemon.
type MCPToolsMsg struct {
	Names []string
}

// CompactedMsg signals that the server compacted the context.
type CompactedMsg struct {
	ModelUsed string
}

// AskUserMsg is sent when the agent's ask_user tool needs user input.
type AskUserMsg struct {
	Prompt string
	AskID  string
}

// TitledMsg signals that the session title and tags were generated.
type TitledMsg struct {
	Title     string
	Tags      string
	ModelUsed string
}

// RetryingMsg signals that the agent is retrying after a rate limit error.
type RetryingMsg struct {
	Attempt int
	WaitMs  int
	Message string
}

// GitAvailableMsg reports git repo availability.
type GitAvailableMsg struct {
	Available bool
	RepoRoot  string
}

// UndoDoneMsg reports undo completion.
type UndoDoneMsg struct {
	RestoredTurn int
	Err          error
}

// RedoDoneMsg reports redo completion.
type RedoDoneMsg struct {
	RestoredTurn int
	Err          error
}

// ShellResultMsg carries the result of a shell command execution.
type ShellResultMsg struct {
	Output string
	Err    error
}

// enterDebounceMsg fires after a short delay to confirm a real Enter (not paste).
type enterDebounceMsg struct{ seq int }

// inputFlushMsg fires after a short delay to flush buffered keystrokes.
type inputFlushMsg struct{}

// HubSyncMsg signals that new memory facts were synced from the hub.
type HubSyncMsg struct {
	Count int
}

// ConsultResponseMsg carries a second-opinion response from the consult model.
type ConsultResponseMsg struct {
	Model string
	Text  string
}

// historyBatchMsg carries a resumed session's rendered lines and messages,
// and signals that history loading is complete.
type historyBatchMsg struct {
	sessionID string
	lines     []string
	msgs      []domain.TranscriptMessage
}

// SessionPickerMsg carries sessions for the picker overlay.
type SessionPickerMsg struct {
	Sessions []domain.Session
	Err      error
}

// NodePickerMsg carries nodes for the node picker overlay.
type NodePickerMsg struct {
	Nodes []*hub.Node
	Err   error
}

// BranchDoneMsg signals that a session branch completed.
type BranchDoneMsg struct {
	Session *domain.Session
	Err     error
}
