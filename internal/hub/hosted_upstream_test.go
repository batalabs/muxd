// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestHostedUpstreamAt_ZAIEndpoints(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		wantPath string
	}{
		{name: "pay-as-you-go Z.ai uses the default API", provider: "zai", wantPath: "/api/paas/v4/chat/completions"},
		{name: "Coding Plan Z.ai uses the coding API", provider: zaiCodingChoice, wantPath: "/api/coding/paas/v4/chat/completions"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotAuth, gotModel string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
				var body struct {
					Model string `json:"model"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				gotModel = body.Model
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\n")
				fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()

			upstream, err := hostedUpstreamAt(tc.provider, srv.URL)
			if err != nil {
				t.Fatalf("hostedUpstreamAt(%q) error = %v", tc.provider, err)
			}
			history := []domain.TranscriptMessage{{Role: "user", Content: "hi"}}
			blocks, _, _, err := upstream.StreamMessage(context.Background(), "fixture-key", "glm-fixture", history, nil, "", provider.StreamCallbacks{})
			if err != nil {
				t.Fatalf("StreamMessage() error = %v", err)
			}
			if gotPath != tc.wantPath {
				t.Errorf("request path = %q, want %q", gotPath, tc.wantPath)
			}
			if gotAuth != "Bearer fixture-key" || gotModel != "glm-fixture" {
				t.Errorf("request auth %q model %q, want the hosted key and model", gotAuth, gotModel)
			}
			if len(blocks) != 1 || blocks[0].Text != "hello" {
				t.Errorf("blocks = %+v, want the streamed reply", blocks)
			}
		})
	}
}

func TestHostedUpstream(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "accepts a plain provider", input: "openai"},
		{name: "accepts pay-as-you-go Z.ai", input: "zai"},
		{name: "accepts the Z.ai Coding Plan", input: zaiCodingChoice},
		{name: "rejects an unknown provider", input: "unknown", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := hostedUpstream(tc.input)
			if (err != nil) != tc.wantErr || (err == nil && p == nil) {
				t.Fatalf("hostedUpstream(%q) = %v, %v; wantErr %v", tc.input, p, err, tc.wantErr)
			}
		})
	}
}

func TestCreateHostedModel_StoresZAICodingPlan(t *testing.T) {
	tests := []struct {
		name       string
		provider   string
		wantStatus int
	}{
		{name: "stores a Coding Plan model", provider: zaiCodingChoice, wantStatus: http.StatusSeeOther},
		{name: "stores a pay-as-you-go Z.ai model", provider: "zai", wantStatus: http.StatusSeeOther},
		{name: "rejects Ollama", provider: "ollama", wantStatus: http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHub(openIdentityTestDB(t), nil, nil, "fixture")
			h.accounts = &hubAccounts{issuer: passwordIssuer, modelSecrets: keyringModelSecrets{}, modelProvider: hostedUpstream}
			form := url.Values{"label": {"GLM"}, "provider": {tc.provider}, "model": {"glm-fixture"}, "credential": {"fixture-key"}}
			req := httptest.NewRequest(http.MethodPost, "/access/models", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.createHostedModel(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusSeeOther {
				return
			}
			models, err := h.hostedModels(context.Background())
			if err != nil || len(models) != 1 || models[0].Provider != tc.provider {
				t.Fatalf("hostedModels() = %+v, %v; want one %q model", models, err, tc.provider)
			}
		})
	}
}

func TestHostedModelsPage_OffersZAICodingPlan(t *testing.T) {
	h := NewHub(openIdentityTestDB(t), nil, nil, "fixture")
	rec := httptest.NewRecorder()
	h.hostedModelsPage(rec, httptest.NewRequest(http.MethodGet, "/access/models", nil))
	// The plain page lists it as an <option>; the React page carries it in
	// its page data.
	if body := rec.Body.String(); !strings.Contains(body, "zai-coding") || !strings.Contains(body, "Z.ai GLM Coding Plan") {
		t.Fatal("hosted models page does not offer the Z.ai GLM Coding Plan")
	}
}
