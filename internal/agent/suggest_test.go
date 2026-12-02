// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// suggestProvider streams a fixed reply and records what it was asked.
type suggestProvider struct {
	reply  string
	err    error
	model  string
	system string
	ctxErr error
	chunks int
}

func (p *suggestProvider) Name() string { return "suggest" }
func (p *suggestProvider) StreamMessage(ctx context.Context, apiKey, modelID string, msgs []domain.TranscriptMessage, tools []provider.ToolSpec, system string, cb provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	p.model, p.system = modelID, system
	if p.err != nil {
		return nil, "", provider.Usage{}, p.err
	}
	for _, r := range p.reply {
		if ctx.Err() != nil {
			p.ctxErr = ctx.Err()
			return nil, "", provider.Usage{}, ctx.Err()
		}
		p.chunks++
		cb.OnText(string(r))
	}
	return []domain.ContentBlock{{Type: "text", Text: p.reply}}, "end_turn", provider.Usage{}, nil
}
func (p *suggestProvider) FetchModels(string) ([]domain.APIModelInfo, error) { return nil, nil }

func TestService_SuggestFollowUp(t *testing.T) {
	exchange := []domain.TranscriptMessage{
		{Role: "user", Content: "add a --verbose flag"},
		{Role: "assistant", Blocks: []domain.ContentBlock{{Type: "tool_use", ToolName: "file_edit"}}},
		{Role: "user", Blocks: []domain.ContentBlock{{Type: "tool_result", ToolResult: "ok"}}},
		{Role: "assistant", Content: "Added the flag in main.go."},
	}
	tests := []struct {
		name      string
		msgs      []domain.TranscriptMessage
		prov      *suggestProvider
		titleModl string
		want      string
		wantErr   bool
		wantModel string
	}{
		{name: "returns the cleaned first line", msgs: exchange, prov: &suggestProvider{reply: "\"Add a test for the verbose flag.\"\nextra"}, want: "Add a test for the verbose flag.", wantModel: "main-model"},
		{name: "uses the title model when set", msgs: exchange, prov: &suggestProvider{reply: "Run the tests"}, titleModl: "cheap", want: "Run the tests", wantModel: "cheap"},
		{name: "NONE means no suggestion", msgs: exchange, prov: &suggestProvider{reply: "NONE"}, want: ""},
		{name: "no exchange yet", msgs: exchange[:1], prov: &suggestProvider{reply: "x"}, wantErr: true},
		{name: "provider failure", msgs: exchange, prov: &suggestProvider{err: errors.New("boom")}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewService("key", "main-model", "label", newMockStore(), &domain.Session{ID: "s"}, tc.prov)
			svc.messages = tc.msgs
			svc.modelTitle = tc.titleModl
			got, err := svc.SuggestFollowUp(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if tc.wantModel != "" && tc.prov.model != tc.wantModel {
				t.Errorf("model = %q, want %q", tc.prov.model, tc.wantModel)
			}
		})
	}
}

func TestService_SuggestFollowUp_CapsOutput(t *testing.T) {
	prov := &suggestProvider{reply: "Refactor " + strings.Repeat("everything ", 200)}
	svc := NewService("key", "m", "label", newMockStore(), &domain.Session{ID: "s"}, prov)
	svc.messages = []domain.TranscriptMessage{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}}
	got, err := svc.SuggestFollowUp(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if prov.chunks > suggestMaxChars+2 || prov.ctxErr == nil {
		t.Errorf("stream was not cut at the cap: %d chunks, ctxErr=%v", prov.chunks, prov.ctxErr)
	}
	if n := len([]rune(got)); n == 0 || n > suggestMaxLen {
		t.Errorf("suggestion length %d: %q", n, got)
	}
}

func TestCleanSuggestion(t *testing.T) {
	tests := map[string]string{
		"  - Run go vet  ":     "Run go vet",
		"1. Commit the change": "Commit the change",
		"`git status`":         "git status",
		"none.":                "",
		"":                     "",
		// Transcript content can steer the side model; terminal control
		// sequences in its reply must never reach the user's terminal.
		"Run \x1b[31mtests\x1b[0m\x07":     "Run [31mtests[0m",
		"Fix\x1b]52;c;cGF5bG9hZA==\x07 it": "Fix]52;c;cGF5bG9hZA== it",
		"Check\u009b2J the log":            "Check2J the log",
	}
	for in, want := range tests {
		if got := cleanSuggestion(in); got != want {
			t.Errorf("cleanSuggestion(%q) = %q, want %q", in, got, want)
		}
	}
}
