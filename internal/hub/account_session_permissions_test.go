// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAllowSessionPermissions(t *testing.T) {
	tests := []struct {
		name, role, body string
		want             bool
	}{
		{"a member auto-approves edits", roleMember, `{"mode":"accept-edits"}`, true},
		{"a member clears the override", roleMember, `{"mode":""}`, true},
		{"a member cannot turn on full auto", roleMember, `{"mode":"full-auto"}`, false},
		{"an admin turns on full auto", roleAdmin, `{"mode":"full-auto"}`, true},
		{"the owner turns on full auto", roleOwner, `{"mode":"full-auto"}`, true},
		{"a malformed body is refused", roleOwner, `{"mode":`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/sessions/s/permissions", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			got := allowSessionPermissions(rec, req, hubDevice{role: tt.role})
			if got != tt.want {
				t.Fatalf("allowed = %v, want %v (HTTP %d %s)", got, tt.want, rec.Code, rec.Body.String())
			}
			if !got {
				return
			}
			// The proxy still forwards the original body.
			if forwarded, _ := io.ReadAll(req.Body); string(forwarded) != tt.body {
				t.Fatalf("forwarded body = %q", forwarded)
			}
		})
	}
	t.Run("the refusal says who may use full auto", func(t *testing.T) {
		rec := httptest.NewRecorder()
		allowSessionPermissions(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"mode":"full-auto"}`)), hubDevice{role: roleMember})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "owner or an admin") {
			t.Fatalf("HTTP %d %q", rec.Code, rec.Body.String())
		}
	})
}
