// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
	"github.com/zalando/go-keyring"
)

type workerInferenceFixture struct {
	t       *testing.T
	started chan struct{}
	stopped chan struct{}
}

func (p *workerInferenceFixture) Name() string { return "fixture" }
func (p *workerInferenceFixture) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

func (p *workerInferenceFixture) StreamMessage(ctx context.Context, key, model string, history []domain.TranscriptMessage, _ []provider.ToolSpec, system string,
	callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	if key != "fixture-only-provider-key-v2" || model != "fixture-model" {
		p.t.Error("provider did not receive the saved Hub credential and model")
		return nil, "", provider.Usage{}, errors.New("unexpected provider input")
	}
	if strings.Contains(system, "generate concise session titles") {
		return []domain.ContentBlock{{Type: "text", Text: "Fixture title"}}, "end_turn", provider.Usage{}, nil
	}
	last := history[len(history)-1]
	if last.Content == "cancel fixture" {
		callbacks.OnText("waiting for cancellation")
		close(p.started)
		<-ctx.Done()
		close(p.stopped)
		return nil, "", provider.Usage{}, ctx.Err()
	}
	for _, block := range last.Blocks {
		if block.Type == "tool_result" {
			reply := block.ToolResult
			callbacks.OnThinking("fixture reasoning")
			callbacks.OnText(reply)
			return []domain.ContentBlock{{Type: "text", Text: reply}}, "end_turn", provider.Usage{InputTokens: 17, OutputTokens: 4}, nil
		}
	}
	if last.Content == "read fixture" {
		return []domain.ContentBlock{{
			Type: "tool_use", ToolName: "file_read", ToolUseID: "fixture-tool-id", ToolInput: map[string]any{"path": "identity.txt"},
		}}, "tool_use", provider.Usage{}, nil
	}
	return nil, "", provider.Usage{}, errors.New("provider error involving " + key)
}

func TestHostedModelTwoWorkersStreamThroughHub(t *testing.T) {
	keyring.MockInit()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db := openIdentityTestDB(t)
	h := NewHub(db, nil, nil, "legacy")
	providerFixture := &workerInferenceFixture{t: t, started: make(chan struct{}), stopped: make(chan struct{})}
	h.accounts = &hubAccounts{issuer: "https://issuer.example", modelSecrets: keyringModelSecrets{},
		modelProvider: func(string) (provider.Provider, error) { return providerFixture, nil }}
	routes := http.NewServeMux()
	h.registerRoutes(routes)
	hubServer := httptest.NewTLSServer(routes)
	defer hubServer.Close()
	h.accounts.origin = hubServer.URL
	h.accounts.host = strings.TrimPrefix(hubServer.URL, "https://")
	priorTransport := http.DefaultTransport
	http.DefaultTransport = hubServer.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = priorTransport })
	now := time.Now()
	owner, err := admitHubMember(ctx, db, h.accounts.issuer, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, cookie, err := issueMemberDevice(ctx, db, owner, browserDevice, "fixture browser", now)
	if err != nil {
		t.Fatal(err)
	}
	chrome := os.Getenv("MUXD_QA_CHROME")
	if chrome != "" {
		routes.HandleFunc("GET /qa/browser", func(w http.ResponseWriter, r *http.Request) {
			h.accounts.setCookie(w, accountCookie, cookie, 60)
			http.Redirect(w, r, "/access/sessions", http.StatusSeeOther)
		})
	}
	_, cli, err := issueMemberDevice(ctx, db, owner, cliDevice, "fixture terminal", now)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, token, browser, origin string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, hubServer.URL+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if browser != "" {
			req.AddCookie(&http.Cookie{Name: accountCookie, Value: browser})
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s got %d, want %d", method, path, rec.Code, status)
		}
		raw := rec.Body.String()
		if strings.Contains(raw, "fixture-only-provider-key") {
			t.Fatalf("%s returned the provider key", path)
		}
		return raw
	}
	form := url.Values{"label": {"Hosted fixture"}, "provider": {"openai"}, "model": {"fixture-model"}, "credential": {"fixture-only-provider-key-v1"}}.Encode()
	request("POST", "/access/models", form, "", cookie, "https://unrelated.example", http.StatusForbidden)
	request("POST", "/access/models", form, "", cookie, hubServer.URL, http.StatusSeeOther)
	request("POST", "/access/models", form, "", cookie, hubServer.URL, http.StatusConflict)
	models, err := h.hostedModels(ctx)
	if err != nil || len(models) != 1 {
		t.Fatalf("hosted inventory count is %d", len(models))
	}
	modelID := models[0].ID
	request("POST", "/access/models/"+modelID+"/credential", "credential=fixture-only-provider-key-v2", "", cookie, hubServer.URL, http.StatusSeeOther)
	request("GET", "/access/models", "", "", cookie, "", http.StatusOK)

	type fixtureWorker struct{ ID, Credential, Workspace string }
	pair := func(native, marker string) fixtureWorker {
		t.Helper()
		workerStore, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		st, err := store.NewFromDB(workerStore)
		if err != nil {
			workerStore.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		workspace := t.TempDir()
		if err := os.WriteFile(filepath.Join(workspace, "identity.txt"), []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		srv := daemon.NewServer(st, "", native, native, nil, &config.Preferences{DaemonAuthToken: "local-" + marker})
		srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, st *store.Store, sess *domain.Session, p provider.Provider) *agent.Service {
			if apiKey != "" || sess.ProjectPath != workspace {
				t.Error("worker agent received an unexpected key or workspace")
			}
			service := agent.NewService(apiKey, modelID, modelLabel, st, sess, p)
			service.Cwd = workspace
			return service
		})
		var handler http.Handler
		backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, values := range r.Header {
				if strings.Contains(strings.Join(values, " "), "fixture-only-provider-key") {
					t.Error("worker received the provider key")
				}
			}
			handler.ServeHTTP(w, r)
		}))
		t.Cleanup(backend.Close)
		invite, err := issueWorkerInvitation(ctx, db, backend.URL, now)
		if err != nil {
			t.Fatal(err)
		}
		worker, secret, err := enrollWorker(ctx, db, invite.secret, "Duplicate name", now)
		if err != nil {
			t.Fatal(err)
		}
		hosted, err := NewHostedProvider(hubServer.URL, worker.workerID, secret)
		if err != nil {
			t.Fatal(err)
		}
		srv.SetHostedProvider(hosted, hosted.CloseHostedExecution)
		srv.SetPairedWorkspace(workspace)
		handler = srv.Handler()
		registration, _ := json.Marshal(map[string]any{"token": "local-" + marker, "workspace": workspace, "model": native, "engines": []string{hostedEngine}})
		request("POST", "/api/worker/register", string(registration), secret, "", "", http.StatusCreated)
		return fixtureWorker{worker.workerID, secret, workspace}
	}
	first := pair("first-native", "workspace-one-marker")
	second := pair("", "workspace-two-marker")
	client := NewAccountHubClient(hubServer.URL, cli)
	nodes, err := client.ListNodes()
	if err != nil || len(nodes) != 2 || nodes[0].Name != nodes[1].Name || nodes[0].ID == nodes[1].ID {
		t.Fatal("worker picker did not keep duplicate display names distinct")
	}
	makeSession := func(worker fixtureWorker, modelCount int) (*daemon.DaemonClient, string) {
		t.Helper()
		choices, err := client.ListAccountModels(worker.ID)
		if err != nil || len(choices) != modelCount || choices[len(choices)-1].ID != modelID || choices[len(choices)-1].Disabled != "" {
			t.Fatal("model inventory did not resolve worker capabilities")
		}
		d := daemon.NewDaemonClient(0)
		d.SetBaseURL(hubServer.URL + "/api/account/nodes/" + worker.ID)
		d.SetAuthToken(cli)
		d.RestrictRedirects()
		id, err := d.CreateSession("untrusted-client-path", modelID)
		if err != nil {
			t.Fatal(err)
		}
		session, err := d.GetSession(id)
		if err != nil || session.ProjectPath != worker.Workspace || session.Model != provider.HostedModelPrefix+modelID {
			t.Fatal("worker did not persist the selected workspace and hosted model")
		}
		return d, id
	}
	firstClient, firstID := makeSession(first, 2)
	secondClient, secondID := makeSession(second, 1)
	request("POST", "/api/worker/"+first.ID+"/heartbeat", `{"engines":["native"]}`, first.Credential, "", "", http.StatusOK)
	if choices, err := client.ListAccountModels(first.ID); err != nil || len(choices) != 2 || choices[1].Disabled == "" {
		t.Fatal("incompatible hosted model could be selected")
	}
	request("POST", "/api/worker/"+first.ID+"/heartbeat", `{"engines":["hub-inference"]}`, first.Credential, "", "", http.StatusOK)
	browserForm := url.Values{"worker": {second.ID}, "model": {modelID}}.Encode()
	request("POST", "/access/sessions", browserForm, "", cookie, "https://unrelated.example", http.StatusForbidden)
	request("POST", "/access/sessions", browserForm, "", cookie, hubServer.URL, http.StatusSeeOther)
	if sessions, err := h.listPinnedSessions(ctx, second.ID, owner, 10); err != nil || len(sessions) != 2 {
		t.Fatal("browser did not create a session with the selected worker and model")
	}
	for _, turn := range []struct {
		Client     *daemon.DaemonClient
		ID, Result string
	}{{firstClient, firstID, "workspace-one-marker"}, {secondClient, secondID, "workspace-two-marker"}} {
		var events strings.Builder
		sawUsage := false
		if err := turn.Client.Submit(turn.ID, "read fixture", nil, "", func(event daemon.SSEEvent) {
			encoded, _ := json.Marshal(event)
			events.Write(encoded)
			sawUsage = sawUsage || (event.InputTokens == 17 && event.OutputTokens == 4)
		}); err != nil {
			t.Fatal(err)
		}
		if got := events.String(); !strings.Contains(got, turn.Result) || !strings.Contains(got, "fixture reasoning") ||
			!sawUsage || strings.Contains(got, "fixture-only-provider-key") {
			t.Fatal("worker did not stream its own real workspace result and usage")
		}
	}
	grant, err := h.issueHostedExecution(ctx, first.ID, firstID, modelID)
	if err != nil {
		t.Fatal(err)
	}
	failure := func(worker fixtureWorker, credential, session string, status int) {
		t.Helper()
		payload, _ := json.Marshal(provider.HostedStreamRequest{SessionID: session, ModelID: modelID})
		req := httptest.NewRequest(http.MethodPost, hubServer.URL+"/api/worker/"+worker.ID+"/inference", strings.NewReader(string(payload)))
		req.Header.Set(provider.HostedGrantHeader, grant)
		req.Header.Set("Authorization", "Bearer "+credential)
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("inference got %d want %d", rec.Code, status)
		}
	}
	failure(second, first.Credential, firstID, http.StatusUnauthorized)
	failure(second, second.Credential, firstID, http.StatusForbidden)
	failure(first, first.Credential, secondID, http.StatusForbidden)
	failure(first, cli, firstID, http.StatusUnauthorized)
	checkGrantRenewedOnUse(t, h, routes, hubServer.URL, first.ID, first.Credential, firstID, modelID, grant)
	request("POST", "/api/worker/"+first.ID+"/offline", "", first.Credential, "", "", http.StatusNoContent)
	if _, err := firstClient.GetSession(firstID); err == nil {
		t.Fatal("offline worker accepted a resume")
	}
	request("POST", "/api/worker/"+first.ID+"/heartbeat", "{}", first.Credential, "", "", http.StatusOK)
	if session, err := firstClient.GetSession(firstID); err != nil || session.ProjectPath != first.Workspace {
		t.Fatal("reconnecting did not restore the pinned session")
	}
	if err := firstClient.RenameSession(firstID, "Pinned fixture"); err != nil {
		t.Fatal(err)
	}
	if branch, err := firstClient.BranchSession(firstID, 0); err != nil || branch.Model != provider.HostedModelPrefix+modelID || branch.ProjectPath != first.Workspace {
		t.Fatal("branch did not preserve the worker and model selection")
	}
	var rejected string
	if err := firstClient.Submit(firstID, "error fixture", nil, "", func(event daemon.SSEEvent) {
		if event.ErrorMsg != "" {
			rejected = event.ErrorMsg
		}
	}); err != nil && rejected == "" {
		rejected = err.Error()
	}
	// The member gets a plain cause, never the provider response.
	if !strings.Contains(rejected, "could not complete the request to the provider") || strings.Contains(rejected, "fixture-only-provider-key") {
		t.Fatal("provider errors were not safely returned to the user")
	}

	done := make(chan error, 1)
	go func() { done <- secondClient.Submit(secondID, "cancel fixture", nil, "", func(daemon.SSEEvent) {}) }()
	select {
	case <-providerFixture.started:
	case <-ctx.Done():
		t.Fatal("provider did not start")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, secondClient.BaseURL()+"/api/sessions/"+secondID+"/cancel", nil)
	req.Header.Set("Authorization", "Bearer "+cli)
	resp, err := hubServer.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel returned HTTP %d", resp.StatusCode)
	}
	select {
	case <-providerFixture.stopped:
	case <-ctx.Done():
		t.Fatal("cancel never reached the provider")
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("cancelled worker never closed the stream")
	}
	if chrome != "" {
		browserCtx, stop := context.WithTimeout(context.Background(), 35*time.Second)
		defer stop()
		script := filepath.Join("..", "..", "scripts", "qa", "account_browser.mjs")
		command := exec.CommandContext(browserCtx, "node", script, chrome, hubServer.URL, second.ID)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("browser QA failed: %v\n%s", err, output)
		} else {
			t.Log(strings.TrimSpace(string(output)))
		}
	}
}

// checkGrantRenewedOnUse proves that an authorized model call extends the
// turn's grant to a full lifetime, so a long turn does not lose it midway,
// and that a closed grant is not brought back.
func checkGrantRenewedOnUse(t *testing.T, h *Hub, routes http.Handler, base, workerID, credential, sessionID, modelID, grant string) {
	t.Helper()
	ctx := context.Background()
	digest := sha256.Sum256([]byte(grant))
	nearExpiry := time.Now().Add(time.Minute).UnixMilli()
	if _, err := h.db.ExecContext(ctx, "UPDATE hub_inference_grants SET expires_at=? WHERE digest=?", nearExpiry, digest[:]); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(provider.HostedStreamRequest{SessionID: sessionID, ModelID: modelID,
		History: []domain.TranscriptMessage{{Role: "user", Content: "read fixture"}}})
	req := httptest.NewRequest(http.MethodPost, base+"/api/worker/"+workerID+"/inference", strings.NewReader(string(payload)))
	req.Header.Set(provider.HostedGrantHeader, grant)
	req.Header.Set("Authorization", "Bearer "+credential)
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result"`) {
		t.Fatalf("inference with a live grant = %d %s", rec.Code, rec.Body)
	}
	var expires int64
	if err := h.db.QueryRowContext(ctx, "SELECT expires_at FROM hub_inference_grants WHERE digest=?", digest[:]).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if min := time.Now().Add(hostedExecutionLifetime - time.Minute).UnixMilli(); expires < min {
		t.Fatalf("grant expiry not renewed on use: %d, want at least %d", expires, min)
	}
	checkGrantCapped(t, h, digest[:])
	if _, err := h.db.ExecContext(ctx, "DELETE FROM hub_inference_grants WHERE digest=?", digest[:]); err != nil {
		t.Fatal(err)
	}
	if got, err := h.renewHostedExecution(ctx, digest[:], nearExpiry, time.Now().UnixMilli(), time.Now()); err != nil || got != nearExpiry {
		t.Fatalf("renewing a closed grant = %d, %v; want it left closed", got, err)
	}
}

// checkGrantCapped proves that use never extends a grant past
// hostedExecutionCap from when it was issued.
func checkGrantCapped(t *testing.T, h *Hub, digest []byte) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	tests := []struct {
		name      string
		issuedAgo time.Duration
		want      func(issued int64) int64
	}{
		{"renews a full lifetime well before the cap", time.Hour,
			func(int64) int64 { return now.Add(hostedExecutionLifetime).UnixMilli() }},
		{"stops at the cap near the end", hostedExecutionCap - 5*time.Minute,
			func(issued int64) int64 { return time.UnixMilli(issued).Add(hostedExecutionCap).UnixMilli() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issued := now.Add(-tt.issuedAgo).UnixMilli()
			expires := now.Add(time.Minute).UnixMilli()
			if _, err := h.db.ExecContext(ctx, "UPDATE hub_inference_grants SET expires_at=?, issued_at=? WHERE digest=?", expires, issued, digest); err != nil {
				t.Fatal(err)
			}
			got, err := h.renewHostedExecution(ctx, digest, expires, issued, now)
			if err != nil || got != tt.want(issued) {
				t.Fatalf("renewed to %d, %v; want %d", got, err, tt.want(issued))
			}
		})
	}
	t.Run("a grant past its cap is not renewed", func(t *testing.T) {
		issued := now.Add(-hostedExecutionCap - time.Minute).UnixMilli()
		expires := now.Add(time.Minute).UnixMilli()
		if _, err := h.db.ExecContext(ctx, "UPDATE hub_inference_grants SET expires_at=?, issued_at=? WHERE digest=?", expires, issued, digest); err != nil {
			t.Fatal(err)
		}
		if got, err := h.renewHostedExecution(ctx, digest, expires, issued, now); err != nil || got != expires {
			t.Fatalf("renewed to %d, %v; want it left at %d", got, err, expires)
		}
	})
}
