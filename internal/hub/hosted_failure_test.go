// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/provider"
)

func TestHostedFailureMessage(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a rejected key", &provider.APIError{StatusCode: 401, Message: "invalid api key sk-secret"}, "replace the key"},
		{"an unknown model", fmt.Errorf("streaming: %w", &provider.APIError{StatusCode: 404}), "does not offer this model"},
		{"a plain HTTP 400 error", errors.New(`HTTP 400: {"error":"model not found"}`), "HTTP 400"},
		{"a quota", &provider.APIError{StatusCode: 429}, "rate limit or quota"},
		{"an outage", &provider.APIError{StatusCode: 503}, "HTTP 503"},
		{"a network failure", errors.New("dial tcp: no such host"), "could not complete the request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hostedFailureMessage(tt.err)
			if !strings.Contains(got, tt.want) {
				t.Errorf("hostedFailureMessage = %q, want it to mention %q", got, tt.want)
			}
			if strings.Contains(got, "sk-secret") || strings.Contains(got, "model not found") {
				t.Errorf("message leaks the provider response: %q", got)
			}
		})
	}
}
