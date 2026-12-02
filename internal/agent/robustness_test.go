// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

func TestSubmit_ParallelToolsCanceledEmitNothingAfterReturn(t *testing.T) {
	const toolCount = 2000
	calls := 0
	prov := &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
		calls++
		if calls > 1 {
			return []domain.ContentBlock{{Type: "text", Text: "done"}}, "end_turn", provider.Usage{}, nil
		}
		blocks := make([]domain.ContentBlock, toolCount)
		for i := range blocks {
			blocks[i] = domain.ContentBlock{Type: "tool_use", ToolUseID: fmt.Sprintf("t%d", i), ToolName: "hub_discovery", ToolInput: map[string]any{"action": "list_workers"}}
		}
		return blocks, "tool_use", provider.Usage{}, nil
	}}

	var finished sync.WaitGroup
	svc := &Service{apiKey: "k", modelID: "stub", prov: prov}
	svc.hubDiscovery = func(context.Context, string) ([]tools.HubNodeInfo, error) {
		defer finished.Done()
		time.Sleep(20 * time.Millisecond)
		return nil, nil
	}

	var returned atomic.Bool
	var late atomic.Int32
	var cancelOnce sync.Once
	runWithTimeout(t, 30*time.Second, func() {
		svc.Submit("go", func(e Event) {
			if returned.Load() {
				late.Add(1)
			}
			if e.Kind == EventToolStart {
				finished.Add(1)
				cancelOnce.Do(svc.Cancel)
			}
		})
		returned.Store(true)
	})
	finished.Wait()

	if n := late.Load(); n > 0 {
		t.Fatalf("%d events were delivered after Submit returned", n)
	}
}

func TestTurnLimitErr_CountsCacheTokens(t *testing.T) {
	prev := provider.PricingMap
	t.Cleanup(func() { provider.PricingMap = prev })
	provider.PricingMap = map[string]domain.ModelPricing{"m": {InputPerMillion: 10, OutputPerMillion: 50}}

	tests := []struct {
		name    string
		usage   provider.Usage
		wantErr bool
	}{
		{"under the cap", provider.Usage{InputTokens: 1000, OutputTokens: 1000}, false},
		{"cache reads push the cost over the cap", provider.Usage{InputTokens: 10, OutputTokens: 10, CacheReadInputTokens: 2_000_000}, true},
		{"cache writes push the cost over the cap", provider.Usage{InputTokens: 10, OutputTokens: 10, CacheCreationInputTokens: 200_000}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{modelID: "m", maxCostPerTurn: 1}
			err := svc.turnLimitErr(tc.usage)
			if (err != nil) != tc.wantErr {
				t.Fatalf("turnLimitErr = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "cost limit") {
				t.Errorf("err = %v, want a cost limit error", err)
			}
		})
	}
}

func TestSubmit_CostCapIncludesCacheTokens(t *testing.T) {
	prev := provider.PricingMap
	t.Cleanup(func() { provider.PricingMap = prev })
	provider.PricingMap = map[string]domain.ModelPricing{"m": {InputPerMillion: 10, OutputPerMillion: 50}}

	prov := &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
		return []domain.ContentBlock{{Type: "text", Text: "hi"}}, "end_turn",
			provider.Usage{InputTokens: 5, OutputTokens: 5, CacheReadInputTokens: 5_000_000}, nil
	}}
	svc := &Service{apiKey: "k", modelID: "m", prov: prov, maxCostPerTurn: 1}

	var gotErr error
	svc.Submit("hi", func(e Event) {
		if e.Kind == EventError {
			gotErr = e.Err
		}
	})
	if gotErr == nil || !strings.Contains(gotErr.Error(), "cost limit") {
		t.Fatalf("err = %v, want a cost limit error", gotErr)
	}
}

func TestSubmit_ProviderErrorReachesEventUnretried(t *testing.T) {
	tests := []struct {
		name      string
		kind      provider.ErrorKind
		status    int
		wantCalls int32
	}{
		{"quota", provider.KindQuota, 429, 1},
		{"auth", provider.KindAuth, 401, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			pe := &provider.ProviderError{Kind: tc.kind, Provider: "zai", Status: tc.status, Message: "msg", Raw: "raw",
				Err: &provider.APIError{StatusCode: tc.status, Message: "raw"}}
			prov := &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
				calls.Add(1)
				return nil, "", provider.Usage{}, pe
			}}
			svc := &Service{apiKey: "k", modelID: "m", prov: prov}

			var gotErr error
			runWithTimeout(t, 5*time.Second, func() {
				svc.Submit("hi", func(e Event) {
					if e.Kind == EventError {
						gotErr = e.Err
					}
				})
			})
			if got, ok := provider.AsProviderError(gotErr); !ok || got != pe {
				t.Fatalf("EventError err = %v, want the provider's *ProviderError", gotErr)
			}
			if n := calls.Load(); n != tc.wantCalls {
				t.Errorf("provider called %d times, want %d", n, tc.wantCalls)
			}
		})
	}
}
