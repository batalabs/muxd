// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
	jose "github.com/go-jose/go-jose/v4"
)

// identityFixture is a local OpenID Connect provider served over HTTPS. The
// next browser sign-in is completed as whichever subject the test selects.
type identityFixture struct {
	server  *httptest.Server
	subject atomic.Value
	mu      sync.Mutex
	nonces  map[string]string
	codes   map[string]string
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", "shared-fixture"))
	if err != nil {
		t.Fatal(err)
	}
	f := &identityFixture{nonces: map[string]string{}, codes: map[string]string{}}
	web := http.NewServeMux()
	web.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		issuer := f.server.URL
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token",
			"jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	web.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "shared-fixture", Use: "sig", Algorithm: "RS256"},
		}})
	})
	web.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		fields := r.URL.Query()
		code := domain.NewUUID()
		f.mu.Lock()
		f.nonces[code], f.codes[code] = fields.Get("nonce"), f.subject.Load().(string)
		f.mu.Unlock()
		target := fields.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {fields.Get("state")}}.Encode()
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
	web.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		code := r.Form.Get("code")
		nonce, subject := f.nonces[code], f.codes[code]
		delete(f.nonces, code)
		delete(f.codes, code)
		f.mu.Unlock()
		if subject == "" {
			http.Error(w, "unknown code", http.StatusBadRequest)
			return
		}
		payload, _ := json.Marshal(map[string]any{
			"iss": f.server.URL, "sub": subject, "aud": "muxd", "nonce": nonce,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		signed, err := signer.Sign(payload)
		if err != nil {
			http.Error(w, "signing failed", http.StatusInternalServerError)
			return
		}
		compact, err := signed.CompactSerialize()
		if err != nil {
			http.Error(w, "serialization failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "fixture", "token_type": "Bearer", "id_token": compact})
	})
	f.server = httptest.NewTLSServer(web)
	t.Cleanup(f.server.Close)
	return f
}

// sharedProvider stands in for the hosted model provider on the Hub.
type sharedProvider struct {
	started chan string
	stopped chan string
}

func (p *sharedProvider) Name() string { return "fixture" }

func (p *sharedProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

func (p *sharedProvider) StreamMessage(ctx context.Context, key, _ string, history []domain.TranscriptMessage, _ []provider.ToolSpec, system string,
	callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	if strings.Contains(system, "generate concise session titles") {
		return []domain.ContentBlock{{Type: "text", Text: "Fixture title"}}, "end_turn", provider.Usage{}, nil
	}
	last := history[len(history)-1]
	for _, block := range last.Blocks {
		if block.Type == "tool_result" {
			callbacks.OnText(block.ToolResult)
			return []domain.ContentBlock{{Type: "text", Text: block.ToolResult}}, "end_turn", provider.Usage{InputTokens: 3, OutputTokens: 2}, nil
		}
	}
	switch {
	case strings.HasPrefix(last.Content, "cancel "):
		callbacks.OnText("waiting for cancellation")
		p.started <- last.Content
		<-ctx.Done()
		p.stopped <- last.Content
		return nil, "", provider.Usage{}, ctx.Err()
	case last.Content == "read fixture":
		return []domain.ContentBlock{{
			Type: "tool_use", ToolName: "file_read", ToolUseID: "shared-tool", ToolInput: map[string]any{"path": "identity.txt"},
		}}, "tool_use", provider.Usage{}, nil
	}
	if key != "shared-provider-key" {
		return nil, "", provider.Usage{}, errors.New("unexpected provider key")
	}
	return nil, "", provider.Usage{}, errors.New("unexpected prompt")
}

// sharedWorker is one paired worker machine behind its own HTTPS endpoint.
type sharedWorker struct {
	ID, Credential, Workspace string
	store                     *store.Store
	backend                   *httptest.Server
	handler                   atomic.Value
}

func (w *sharedWorker) start(t *testing.T, h *Hub, origin, token string, api func(method, path, bearer, body string, want int) string) {
	t.Helper()
	srv := daemon.NewServer(w.store, "", "", "", nil, &config.Preferences{DaemonAuthToken: token})
	srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, st *store.Store, sess *domain.Session, p provider.Provider) *agent.Service {
		service := agent.NewService(apiKey, modelID, modelLabel, st, sess, p)
		service.Cwd = w.Workspace
		return service
	})
	hosted, err := NewHostedProvider(origin, w.ID, w.Credential)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetHostedProvider(hosted, hosted.CloseHostedExecution)
	srv.SetPairedWorkspace(w.Workspace)
	w.handler.Store(srv.Handler())
	registration, _ := json.Marshal(map[string]any{"token": token, "workspace": w.Workspace, "engines": []string{hostedEngine}})
	var result struct{ ID string }
	if err := json.Unmarshal([]byte(api("POST", "/api/worker/register", w.Credential, string(registration), http.StatusCreated)), &result); err != nil || result.ID != w.ID {
		t.Fatal("worker registration changed its identity")
	}
}

func mustJar(t *testing.T) http.CookieJar {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return jar
}
