// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"time"
)

// ---------------------------------------------------------------------------
// Channel types — transport-independent message format
// ---------------------------------------------------------------------------

// ChannelMessage is the universal message format for worker communication.
// The hub and agent never see Slack, email, or SMS directly — everything
// flows through this type.
type ChannelMessage struct {
	ID             string            // unique message ID
	ChannelType    string            // "slack", "email", "sms", "webhook"
	ConversationID string            // thread/channel/phone/email thread
	From           string            // who sent it (user ID, email, phone)
	FromName       string            // human-readable sender name
	WorkerID       string            // which worker this is for
	Body           string            // the actual text content
	IsDM           bool              // true = direct message, false = channel/group
	Metadata       map[string]string // channel-specific extras (subject, channel name, etc.)
	Timestamp      time.Time
}

// ---------------------------------------------------------------------------
// Channel interface — each transport implements this
// ---------------------------------------------------------------------------

// Channel is the interface that each transport (Slack, email, SMS) implements.
// The hub runs a router that connects channels to workers.
type Channel interface {
	// Type returns the channel identifier: "slack", "email", "sms", etc.
	Type() string

	// Start begins listening for incoming messages. Returns a read-only
	// channel that the hub router consumes. Blocks until ctx is canceled.
	Start(ctx context.Context) (<-chan ChannelMessage, error)

	// Send delivers an outbound message through this channel.
	// The hub calls this with the agent's response.
	Send(ctx context.Context, msg ChannelMessage) error

	// Stop shuts down the connection cleanly.
	Stop()
}

// ---------------------------------------------------------------------------
// Worker scope / guardrails
// ---------------------------------------------------------------------------

// WorkerScope defines the hard limits on what a worker can do.
// These are enforced at the tool execution layer, not just the prompt.
type WorkerScope struct {
	// Tools is the allowlist of tool names the worker may use.
	// Empty means all tools available.
	Tools []string `json:"tools"`

	// Repos is the list of directory paths the worker may access.
	// Empty means all directories.
	Repos []string `json:"repos"`

	// MaxTokensPerTurn caps the token usage per agent turn.
	MaxTokensPerTurn int `json:"max_tokens_per_turn"`

	// MaxCostPerDay caps the estimated cost per day in USD.
	MaxCostPerDay float64 `json:"max_cost_per_day"`

	// MaxIterations caps the agent loop iterations per turn.
	MaxIterations int `json:"max_iterations"`
}

// SlackChannelConfig holds Slack bot configuration.
type SlackChannelConfig struct {
	BotToken string `json:"bot_token"` // xoxb-...
	AppToken string `json:"app_token"` // xapp-... (for Socket Mode)
}
