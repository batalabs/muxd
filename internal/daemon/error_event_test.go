// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/batalabs/muxd/internal/provider"
)

func TestErrorEventData(t *testing.T) {
	pe := &provider.ProviderError{Kind: provider.KindQuota, Provider: "zai", Status: 429, Message: "No plan.", Raw: "1113"}
	tests := []struct {
		name      string
		err       error
		wantError string
		wantKind  provider.ErrorKind
	}{
		{"nil error", nil, "unknown error", ""},
		{"plain error", errors.New("boom"), "boom", ""},
		{"wrapped provider error", fmt.Errorf("turn: %w", pe), "turn: " + pe.Error(), provider.KindQuota},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(errorEventData(tt.err))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Error         string                  `json:"error"`
				ProviderError *provider.ProviderError `json:"provider_error"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Error != tt.wantError {
				t.Fatalf("error = %q, want %q", got.Error, tt.wantError)
			}
			if tt.wantKind == "" {
				if got.ProviderError != nil {
					t.Fatalf("provider_error = %+v, want none", got.ProviderError)
				}
				return
			}
			if got.ProviderError == nil || got.ProviderError.Kind != tt.wantKind || got.ProviderError.Message != "No plan." {
				t.Fatalf("provider_error = %+v, want kind %q", got.ProviderError, tt.wantKind)
			}
		})
	}
}
