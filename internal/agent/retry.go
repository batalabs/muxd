// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

const (
	maxRetries       = 5
	retryInitialWait = 2 * time.Second
	retryMaxWait     = 30 * time.Second
	retryMultiplier  = 2
)

// callProviderWithRetry wraps the provider API call with exponential backoff
// for retryable errors (rate limits, overloads). It stops retrying once ctx
// is done.
func (a *Service) callProviderWithRetry(
	ctx context.Context,
	messages []domain.TranscriptMessage,
	toolSpecs []provider.ToolSpec,
	system string,
	onDelta func(string),
	onThinking func(string),
	onEvent EventFunc,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	wait := retryInitialWait

	for attempt := 0; attempt <= maxRetries; attempt++ {
		var blocks []domain.ContentBlock
		var stopReason string
		var usage provider.Usage
		var err error

		a.mu.Lock()
		prov := a.prov
		apiKey := a.apiKey
		modelID := a.modelID
		a.mu.Unlock()

		if prov == nil {
			return nil, "", provider.Usage{}, fmt.Errorf("no provider configured; use /config set model <provider>/<model>")
		}
		blocks, stopReason, usage, err = prov.StreamMessage(
			ctx, apiKey, modelID, messages, toolSpecs, system,
			provider.StreamCallbacks{OnText: onDelta, OnThinking: onThinking},
		)

		if err == nil {
			return blocks, stopReason, usage, nil
		}

		// A done context fails every further attempt, so retrying only delays
		// the caller (e.g. a client that disconnected mid-request).
		if attempt >= maxRetries || ctx.Err() != nil {
			return nil, "", provider.Usage{}, err
		}

		// Determine if error is retryable and what to wait
		// A classified failure that waiting cannot fix (no credit, bad key,
		// unknown model, rejected request) goes straight to the user, even
		// when its HTTP status (e.g. Z.ai's 429 for no balance) looks retryable.
		if pe, ok := provider.AsProviderError(err); ok && !pe.Retryable() {
			return nil, "", provider.Usage{}, err
		}

		retryWait := wait
		msg := ""
		var apiErr *provider.APIError
		if errors.As(err, &apiErr) && apiErr.IsRetryable() {
			// API error (429, 503, 529) -prefer server's Retry-After, but cap it.
			if apiErr.RetryAfterMs > 0 {
				retryWait = time.Duration(apiErr.RetryAfterMs) * time.Millisecond
			}
			if retryWait > retryMaxWait {
				retryWait = retryMaxWait
			}
			label := "Rate limited"
			if apiErr.StatusCode == 529 || apiErr.ErrorType == "overloaded_error" {
				label = "API overloaded"
			} else if apiErr.StatusCode == 503 {
				label = "Service unavailable"
			}
			msg = fmt.Sprintf("%s -retrying in %s (attempt %d/%d)", label, retryWait.Round(time.Millisecond), attempt+1, maxRetries)
		} else if isStreamError(err) {
			// Stream dropped mid-response (EOF, connection reset) -retry with backoff.
			// Flush stale pooled connections so the next attempt gets a fresh TCP/TLS
			// connection. Go's Transport only auto-retries stale connections for
			// idempotent methods (GET), not POST.
			provider.CloseIdleConnections()
			if retryWait > retryMaxWait {
				retryWait = retryMaxWait
			}
			msg = fmt.Sprintf("Connection lost -retrying in %s (attempt %d/%d)", retryWait.Round(time.Millisecond), attempt+1, maxRetries)
		} else if a.isTransportCancel(err) {
			// Context canceled by transport timeout (e.g. streamIdleTimeout),
			// not by user. Safe to retry with fresh connection.
			provider.CloseIdleConnections()
			if retryWait > retryMaxWait {
				retryWait = retryMaxWait
			}
			msg = fmt.Sprintf("Request timed out -retrying in %s (attempt %d/%d)", retryWait.Round(time.Millisecond), attempt+1, maxRetries)
		} else {
			// Non-retryable error (auth, invalid request, user cancel, etc.)
			return nil, "", provider.Usage{}, err
		}
		onEvent(Event{
			Kind:         EventRetrying,
			RetryAttempt: attempt + 1,
			RetryAfter:   retryWait,
			RetryMessage: msg,
		})

		a.warnf("retry: %s wait=%s attempt=%d/%d model=%s", msg, retryWait.Round(time.Millisecond), attempt+1, maxRetries, a.modelID)

		if !a.sleepWithCancel(ctx, retryWait) {
			return nil, "", provider.Usage{}, fmt.Errorf("canceled during retry wait")
		}

		// Exponential backoff for next attempt
		wait *= retryMultiplier
		if wait > retryMaxWait {
			wait = retryMaxWait
		}
	}

	return nil, "", provider.Usage{}, fmt.Errorf("max retries exceeded")
}

// isStreamError returns true for transient stream/connection errors that are
// worth retrying (e.g., connection dropped mid-response).
func isStreamError(err error) bool {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "unexpected EOF") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "HTTP/1.x transport connection broken") ||
		strings.Contains(msg, "malformed chunked encoding") ||
		strings.Contains(msg, "chunked line ends with bare LF") ||
		strings.Contains(msg, "invalid byte in chunk length") ||
		strings.Contains(msg, "reading stream:") ||
		strings.Contains(msg, "response body closed") ||
		strings.Contains(msg, "stream error") ||
		strings.Contains(msg, "use of closed network connection")
}

// isTransportCancel returns true when the error is a context cancellation
// caused by a transport timeout (e.g. streamIdleTimeout closing the body)
// rather than an explicit user cancel. User-initiated cancellation sets
// a.canceled = true before canceling the context, so we can distinguish
// the two cases.
func (a *Service) isTransportCancel(err error) bool {
	if !strings.Contains(err.Error(), "context canceled") &&
		!strings.Contains(err.Error(), "context deadline") {
		return false
	}
	a.mu.Lock()
	canceled := a.canceled
	a.mu.Unlock()
	// If the user didn't explicitly cancel, this is a transport-level cancel.
	return !canceled
}

// sleepWithCancel waits for the given duration, returning early when ctx is
// done or the user cancels (checked every 100ms). Returns true if the sleep
// completed, false if canceled.
func (a *Service) sleepWithCancel(ctx context.Context, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return true
		}
		if a.isCanceled() {
			return false
		}
		step := time.NewTimer(min(100*time.Millisecond, remaining))
		select {
		case <-ctx.Done():
			step.Stop()
			return false
		case <-step.C:
		}
	}
}
