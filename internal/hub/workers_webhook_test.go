// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

func githubSignature(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyGitHubSignature(t *testing.T) {
	body := []byte(`{"action":"opened"}`)
	tests := []struct {
		name      string
		signature string
		secret    string
		want      bool
	}{
		{name: "accepts a valid signature", signature: githubSignature(body, "s3cret"), secret: "s3cret", want: true},
		{name: "rejects a signature made with another secret", signature: githubSignature(body, "other"), secret: "s3cret"},
		{name: "rejects a missing signature", secret: "s3cret"},
		{name: "rejects a signature without the sha256 prefix", signature: "abc", secret: "s3cret"},
		{name: "rejects every request when the agent has no secret", signature: "sha256=abc"},
		{name: "rejects an unsigned request when the agent has no secret"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := verifyGitHubSignature(body, tc.signature, tc.secret); got != tc.want {
				t.Errorf("verifyGitHubSignature() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHub_handleGitHubWebhook_rejectsOversizedBody(t *testing.T) {
	h := newTestHub(t)
	h.SetStore(store.NewStoreWithDB(h.db))
	if err := h.store.CreateWorker(&domain.Worker{
		ID: domain.NewUUID(), Name: "pr-reviewer", Role: "code_reviewer", Channels: `[]`, ToolScope: `[]`,
		Scope: `{}`, Triggers: `[]`, ReviewMode: "auto", Status: "idle", WebhookSecret: "s3cret",
	}); err != nil {
		t.Fatalf("CreateWorker: %v", err)
	}
	body := bytes.Repeat([]byte(" "), maxWebhookBody+1)
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/github", bytes.NewReader(body))
	req.Header.Set("X-Hub-Signature-256", githubSignature(body, "s3cret"))
	w := httptest.NewRecorder()
	h.handleGitHubWebhook(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusRequestEntityTooLarge)
	}
}
