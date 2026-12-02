// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/provider"
)

func TestModel_RenderTurnError(t *testing.T) {
	pe := &provider.ProviderError{Kind: provider.KindAuth, Provider: "zai", Status: 401, Message: "Z.ai rejected the API key. Check it on the Model page.", Raw: `{"error":"invalid key"}`}
	tests := []struct {
		name    string
		err     error
		want    []string
		notWant []string
	}{
		{"plain error", errors.New("connection reset"), []string{"✗ connection reset"}, []string{"Error:"}},
		{"provider error shows the explanation and the raw detail", pe, []string{"✗ Z.ai rejected the API key", "zai HTTP 401: {\"error\":\"invalid key\"}"}, nil},
		{"provider error without raw text has no detail line", &provider.ProviderError{Kind: provider.KindNetwork, Message: "Could not reach the provider."}, []string{"✗ Could not reach the provider."}, []string{"HTTP"}},
	}
	m := Model{width: 100}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ansi.Strip(m.renderTurnError(tt.err))
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in:\n%s", w, got)
				}
			}
		})
	}
}
