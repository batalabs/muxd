// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBufferProxiedBody(t *testing.T) {
	tests := []struct {
		name          string
		size          int
		unknownLength bool
		wantOK        bool
	}{
		{name: "passes a small body", size: 100, wantOK: true},
		{name: "passes a body at the cap", size: maxProxiedSubmitBody, wantOK: true},
		{name: "refuses a declared length over the cap", size: maxProxiedSubmitBody + 1},
		{name: "refuses a streamed body over the cap", size: maxProxiedSubmitBody + 1, unknownLength: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Repeat([]byte("a"), tc.size)
			req := httptest.NewRequest(http.MethodPost, "/submit", bytes.NewReader(body))
			if tc.unknownLength {
				req.ContentLength = -1
				req.Body = io.NopCloser(bytes.NewReader(body))
			}
			rec := httptest.NewRecorder()
			ok := bufferProxiedBody(rec, req, maxProxiedSubmitBody)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				if rec.Code != http.StatusRequestEntityTooLarge {
					t.Fatalf("status %d, want 413", rec.Code)
				}
				return
			}
			got, err := io.ReadAll(req.Body)
			if err != nil || len(got) != tc.size || req.ContentLength != int64(tc.size) {
				t.Fatalf("forwarded %d bytes (Content-Length %d), %v", len(got), req.ContentLength, err)
			}
		})
	}
}

func TestAccountSubmitBodyCap(t *testing.T) {
	f := newDispatchFixture(t)
	path := "/api/account/nodes/" + f.alpha.ID + "/api/sessions/" + f.memberSession + "/submit"
	huge := `{"text":"` + strings.Repeat("a", maxProxiedSubmitBody) + `"}`
	status, raw := f.call(http.MethodPost, path, f.memberCLI, huge)
	if status != http.StatusRequestEntityTooLarge || !strings.Contains(raw, msgSubmitTooLarge) {
		t.Fatalf("oversized submit: %d %s", status, raw)
	}
}
