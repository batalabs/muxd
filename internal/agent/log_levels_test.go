// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// Failure lines reach the Hub at warn or error level so its Logs page can
// colour and filter them.
func TestService_FailureLogLevels(t *testing.T) {
	tests := []struct {
		name      string
		stream    func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error)
		wantLevel string
		wantText  string
	}{
		{
			name: "a provider failure is an error",
			stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
				return nil, "", provider.Usage{}, errors.New("bad request")
			},
			wantLevel: "error", wantText: "API error:",
		},
		{
			name: "an empty response is a warning",
			stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
				return nil, "tool_use", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
			},
			wantLevel: "warn", wantText: "empty_response:",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var lines []string
			logger := &config.Logger{} // no file: never touches the real profile
			logger.SetForwarder(func(level, message string) {
				mu.Lock()
				defer mu.Unlock()
				lines = append(lines, level+" "+message)
			})
			svc := &Service{apiKey: "k", modelID: "stub", prov: &funcProvider{stream: tc.stream}}
			svc.SetLogger(logger)
			runWithTimeout(t, 5*time.Second, func() { svc.Submit("hi", func(Event) {}) })

			deadline := time.Now().Add(2 * time.Second)
			for {
				mu.Lock()
				got := append([]string(nil), lines...)
				mu.Unlock()
				for _, line := range got {
					if strings.HasPrefix(line, tc.wantLevel+" "+tc.wantText) {
						return
					}
				}
				if time.Now().After(deadline) {
					t.Fatalf("no %s line starting %q forwarded; got %q", tc.wantLevel, tc.wantText, got)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
