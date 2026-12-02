// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package domain

import (
	"time"
)

// Worker represents an autonomous agent with communication channels.
// Workers receive messages through channels (Slack, email, SMS) and
// respond using their persona and tool scope.
type Worker struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Role          string    `json:"role"`        // e.g. "code_reviewer", "bug_triage"
	Persona       string    `json:"persona"`     // system prompt / role definition
	SessionID     string    `json:"session_id"`  // underlying muxd session
	NodeID        string    `json:"node_id"`     // hub node this worker is pinned to
	Channels      string    `json:"channels"`    // JSON: ["slack","email"] — which channels this worker listens on
	Triggers      string    `json:"triggers"`    // JSON: kept for backward compat / webhook fallback
	ToolScope     string    `json:"tool_scope"`  // JSON: ["file_read","grep","bash",...] — allowed tools
	Scope         string    `json:"scope"`       // JSON: WorkerScope — hard limits (repos, tokens, cost)
	ReviewMode    string    `json:"review_mode"` // "auto", "review_first", "off"
	Status        string    `json:"status"`      // "idle", "working", "error"
	WebhookSecret string    `json:"-"`           // HMAC secret for webhook verification
	ChannelConfig string    `json:"-"`           // JSON: per-channel settings; secrets live in the credential store (see hub/agent_secrets.go)
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// WorkerActivity represents a single action taken by a worker.
type WorkerActivity struct {
	ID        string    `json:"id"`
	WorkerID  string    `json:"worker_id"`
	Kind      string    `json:"kind"`     // "inbound", "output", "review", "error"
	Content   string    `json:"content"`  // the actual output or trigger description
	Status    string    `json:"status"`   // "pending", "approved", "rejected", "sent", "received", "error"
	Metadata  string    `json:"metadata"` // JSON: extra info (channel, repo, pr_number, etc.)
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
