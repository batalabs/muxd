// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// keyLister is a provider whose model list answers from a table of keys.
// Only FetchModels is used by the key check.
type keyLister struct {
	provider.Provider
	keys   map[string]bool
	models []domain.APIModelInfo
	err    error
}

func (k keyLister) FetchModels(key string) ([]domain.APIModelInfo, error) {
	if k.err != nil {
		return nil, k.err
	}
	if !k.keys[key] {
		return nil, errors.New(`HTTP 401: {"error":{"message":"token expired or incorrect"}}`)
	}
	return k.models, nil
}

func TestCheckModelKey(t *testing.T) {
	models := []domain.APIModelInfo{{ID: "glm-5.3"}, {ID: "glm-4.6"}}
	tests := []struct {
		name         string
		lister       keyLister
		key, model   string
		wantRejected bool
		wantWarning  string
	}{
		{"a good key and a listed model pass quietly", keyLister{keys: map[string]bool{"good": true}, models: models}, "good", "glm-5.3", false, ""},
		{"a refused key is rejected", keyLister{keys: map[string]bool{"good": true}}, "123", "glm-5.3", true, ""},
		{"an unlisted model warns", keyLister{keys: map[string]bool{"good": true}, models: models}, "good", "glm-9", false, "does not include glm-9"},
		{"an empty model list does not warn", keyLister{keys: map[string]bool{"good": true}}, "good", "glm-9", false, ""},
		{"a provider without a model list only warns", keyLister{err: &provider.APIError{StatusCode: 404}}, "good", "glm-5.3", false, "HTTP 404"},
		{"a network failure only warns", keyLister{err: errors.New("dial tcp: no such host")}, "good", "glm-5.3", false, "could not reach"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHub(openIdentityTestDB(t), nil, nil, "fixture")
			h.accounts = &hubAccounts{verifyModelKeys: true,
				modelProvider: func(string) (provider.Provider, error) { return tt.lister, nil }}
			got := h.checkModelKey(context.Background(), "zai-coding", tt.model, tt.key)
			if got.rejected != tt.wantRejected {
				t.Fatalf("rejected = %v, want %v", got.rejected, tt.wantRejected)
			}
			if tt.wantWarning == "" && got.warning != "" || !strings.Contains(got.warning, tt.wantWarning) {
				t.Fatalf("warning = %q, want %q", got.warning, tt.wantWarning)
			}
		})
	}
}

func TestHostedModels_RejectAKeyTheProviderRefuses(t *testing.T) {
	f := newPasswordHub(t)
	secrets := &memModelSecrets{keys: map[string]string{}}
	f.h.accounts.modelSecrets = secrets
	f.h.accounts.verifyModelKeys = true
	f.h.accounts.modelProvider = func(string) (provider.Provider, error) {
		return keyLister{keys: map[string]bool{"real-key": true}}, nil
	}
	owner := f.setupOwner()
	add := url.Values{"label": {"GLM"}, "provider": {"zai-coding"}, "model": {"glm-5.3"}, "credential": {"123"}}

	status, body := f.postJSON(owner, "/access/models", add)
	var failure struct{ Error string }
	if status != http.StatusBadRequest || json.Unmarshal([]byte(body), &failure) != nil || !strings.Contains(failure.Error, "rejected this key") {
		t.Fatalf("adding with a refused key = HTTP %d: %s", status, body)
	}
	if models, _ := f.h.hostedModels(context.Background()); len(models) != 0 || len(secrets.keys) != 0 {
		t.Fatalf("a refused key was saved: %d models, %d keys", len(models), len(secrets.keys))
	}

	add.Set("credential", "real-key")
	if status, body := f.postJSON(owner, "/access/models", add); status != http.StatusOK {
		t.Fatalf("adding with a good key = HTTP %d: %s", status, body)
	}
	models, _ := f.h.hostedModels(context.Background())
	status, body = f.postJSON(owner, "/access/models/"+models[0].ID+"/credential", url.Values{"credential": {"wrong"}})
	if status != http.StatusBadRequest || !strings.Contains(body, "rejected this key") {
		t.Fatalf("replacing with a refused key = HTTP %d: %s", status, body)
	}
	if key, _ := secrets.Get(models[0].ID); key != "real-key" {
		t.Fatal("a refused replacement overwrote the working key")
	}
}
