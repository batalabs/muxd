// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package sse

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/provider"
)

func TestParseStream_ErrorEventProviderError(t *testing.T) {
	tests := []struct {
		name     string
		data     string
		wantKind provider.ErrorKind
	}{
		{"classified provider failure", `{"error":"raw text","provider_error":{"kind":"quota","provider":"zai","status":429,"message":"Your Z.ai account has no balance or plan.","raw":"1113"}}`, provider.KindQuota},
		{"older worker without the field", `{"error":"raw text"}`, ""},
		{"malformed field is ignored", `{"error":"raw text","provider_error":"oops"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stream := "event: error\ndata: " + tt.data + "\n\n"
			var got Event
			err := ParseStream(strings.NewReader(stream), func(evt Event) { got = evt })
			if err != nil {
				t.Fatal(err)
			}
			if got.ErrorMsg != "raw text" {
				t.Fatalf("ErrorMsg = %q, want the plain error kept for display", got.ErrorMsg)
			}
			if tt.wantKind == "" {
				if got.ProviderError != nil {
					t.Fatalf("ProviderError = %+v, want nil", got.ProviderError)
				}
				return
			}
			if got.ProviderError == nil || got.ProviderError.Kind != tt.wantKind || got.ProviderError.Message == "" {
				t.Fatalf("ProviderError = %+v, want kind %q with a message", got.ProviderError, tt.wantKind)
			}
		})
	}
}
