// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

const HostedModelPrefix = "hub:"
const HostedGrantHeader = "Muxd-Execution-Grant"
const HostedStreamMediaType = "application/x-ndjson"

// HostedModelID extracts the stable catalog ID from a worker session model.
func HostedModelID(sessionModel string) (string, bool) {
	return strings.CutPrefix(sessionModel, HostedModelPrefix)
}

type HostedStreamRequest struct {
	SessionID string                     `json:"session_id"`
	ModelID   string                     `json:"model_id"`
	History   []domain.TranscriptMessage `json:"history"`
	Tools     []ToolSpec                 `json:"tools"`
	System    string                     `json:"system"`
}

type HostedStreamEvent struct {
	Kind       string                `json:"kind"`
	Text       string                `json:"text,omitempty"`
	Blocks     []domain.ContentBlock `json:"blocks,omitempty"`
	StopReason string                `json:"stop_reason,omitempty"`
	Usage      *Usage                `json:"usage,omitempty"`
}

type hostedExecutionKey struct{}

type HostedExecution struct{ SessionID, Grant string }

func WithHostedExecution(ctx context.Context, sessionID, grant string) context.Context {
	return context.WithValue(ctx, hostedExecutionKey{}, HostedExecution{SessionID: sessionID, Grant: grant})
}

func HostedExecutionFrom(ctx context.Context) (HostedExecution, bool) {
	turn, ok := ctx.Value(hostedExecutionKey{}).(HostedExecution)
	return turn, ok && turn.SessionID != "" && turn.Grant != ""
}
