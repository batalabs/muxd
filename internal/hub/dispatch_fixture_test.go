// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// dispatchProvider is a scripted model. "needs approval" asks to run bash,
// "slow" streams until cancelled, and anything else is echoed with the model.
type dispatchProvider struct{ calls atomic.Int32 }

func (p *dispatchProvider) Name() string { return "fixture" }
func (p *dispatchProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

func (p *dispatchProvider) StreamMessage(ctx context.Context, _, model string, history []domain.TranscriptMessage, _ []provider.ToolSpec, system string,
	callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	if strings.Contains(system, "generate concise session titles") || callbacks.OnText == nil {
		// Titles and background summaries are not part of the user turn.
		return []domain.ContentBlock{{Type: "text", Text: "{}"}}, "end_turn", provider.Usage{}, nil
	}
	p.calls.Add(1)
	last := history[len(history)-1]
	switch last.Content {
	case "needs approval":
		return []domain.ContentBlock{{Type: "tool_use", ToolName: "bash", ToolUseID: "fixture-bash",
			ToolInput: map[string]any{"command": "echo approved"}}}, "tool_use", provider.Usage{}, nil
	case "slow":
		callbacks.OnText("started")
		<-ctx.Done()
		return nil, "", provider.Usage{}, ctx.Err()
	}
	reply := "echo: " + last.Content + " via " + model
	callbacks.OnText(reply)
	return []domain.ContentBlock{{Type: "text", Text: reply}}, "end_turn", provider.Usage{InputTokens: 3, OutputTokens: 2}, nil
}

type dispatchWorker struct {
	ID, Name, Credential, Workspace string
	node                            *Node
}

type dispatchFixture struct {
	t                     *testing.T
	ctx                   context.Context
	h                     *Hub
	routes                *http.ServeMux
	url                   string
	owner, member, other  string
	memberCLI, otherCLI   string
	workerModel           *dispatchProvider
	hostedUpstream        *dispatchProvider
	hostedModelID         string
	alpha, bravo, charlie dispatchWorker
	delta                 dispatchWorker
	memberSession         string // member's session on alpha
	otherSession          string // other member's session on alpha
	workers               map[string]dispatchWorker
	nativeModel           string
}

// newDispatchFixture starts a TLS Hub with four enrolled workers backed by
// real worker servers. member may use alpha, bravo and the offline delta;
// other may use alpha and charlie.
func newDispatchFixture(t *testing.T) *dispatchFixture {
	t.Helper()
	keyring.MockInit()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	db := openIdentityTestDB(t)
	f := &dispatchFixture{t: t, ctx: ctx, h: NewHub(db, nil, nil, "legacy"), workerModel: &dispatchProvider{},
		hostedUpstream: &dispatchProvider{}, nativeModel: "native-model", workers: map[string]dispatchWorker{}}
	f.h.accounts = &hubAccounts{issuer: "https://issuer.example", modelSecrets: keyringModelSecrets{},
		modelProvider: func(string) (provider.Provider, error) { return f.hostedUpstream, nil }}
	f.routes = http.NewServeMux()
	f.h.registerRoutes(f.routes)
	server := httptest.NewTLSServer(f.routes)
	t.Cleanup(server.Close)
	f.url = server.URL
	f.h.accounts.origin = server.URL
	f.h.accounts.host = strings.TrimPrefix(server.URL, "https://")
	prior := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = prior })

	var err error
	now := time.Now()
	if f.owner, err = admitHubMember(ctx, db, f.h.accounts.issuer, "owner", "owner"); err != nil {
		t.Fatal(err)
	}
	if f.member, err = admitHubMember(ctx, db, f.h.accounts.issuer, "member", "member"); err != nil {
		t.Fatal(err)
	}
	if f.other, err = admitHubMember(ctx, db, f.h.accounts.issuer, "other", "member"); err != nil {
		t.Fatal(err)
	}
	if _, f.memberCLI, err = issueMemberDevice(ctx, db, f.member, cliDevice, "member terminal", now); err != nil {
		t.Fatal(err)
	}
	if _, f.otherCLI, err = issueMemberDevice(ctx, db, f.other, cliDevice, "other terminal", now); err != nil {
		t.Fatal(err)
	}
	f.hostedModelID = domain.NewUUID()
	if _, err := db.Exec("INSERT INTO hub_hosted_models(id,label,provider,upstream_model) VALUES (?,?,?,?)",
		f.hostedModelID, "Hosted fixture", "openai", "upstream-model"); err != nil {
		t.Fatal(err)
	}
	if err := (keyringModelSecrets{}).Set(f.hostedModelID, "fixture-hosted-key"); err != nil {
		t.Fatal(err)
	}
	f.alpha = f.pair("alpha")
	f.bravo = f.pair("bravo")
	f.charlie = f.pair("charlie")
	f.delta = f.pair("delta")
	f.grant(f.member, f.alpha, f.bravo, f.delta)
	f.grant(f.other, f.alpha, f.charlie)
	f.api(http.MethodPost, "/api/worker/"+f.delta.ID+"/offline", f.delta.Credential, "", http.StatusNoContent)
	f.memberSession = f.createSession(f.alpha, f.memberCLI)
	f.otherSession = f.createSession(f.alpha, f.otherCLI)
	return f
}

// pair enrolls a worker named name, backed by a real worker server over TLS.
func (f *dispatchFixture) pair(name string) dispatchWorker {
	t := f.t
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.NewFromDB(raw)
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "identity.txt"), []byte(name), 0600); err != nil {
		t.Fatal(err)
	}
	token := "local-" + name
	srv := daemon.NewServer(st, "fixture-worker-key", f.nativeModel, f.nativeModel, f.workerModel, &config.Preferences{DaemonAuthToken: token})
	srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, st *store.Store, sess *domain.Session, p provider.Provider) *agent.Service {
		service := agent.NewService(apiKey, modelID, modelLabel, st, sess, p)
		service.Cwd = workspace
		return service
	})
	backend := httptest.NewTLSServer(nil)
	t.Cleanup(backend.Close)
	invite, err := issueWorkerInvitation(f.ctx, f.h.db, backend.URL, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	device, secret, err := enrollWorker(f.ctx, f.h.db, invite.secret, name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	hosted, err := NewHostedProvider(f.url, device.workerID, secret)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetHostedProvider(hosted, hosted.CloseHostedExecution)
	srv.SetPairedWorkspace(workspace)
	backend.Config.Handler = srv.Handler()
	registration, _ := json.Marshal(map[string]any{"token": token, "workspace": workspace, "model": f.nativeModel,
		"engines": []string{hostedEngine}, "platform": "linux", "arch": "amd64", "tools": []string{"bash", "file_read"}})
	f.api(http.MethodPost, "/api/worker/register", secret, string(registration), http.StatusCreated)
	worker := dispatchWorker{ID: device.workerID, Name: name, Credential: secret, Workspace: workspace, node: f.h.getNode(device.workerID)}
	f.workers[worker.ID] = worker
	return worker
}

func (f *dispatchFixture) grant(member string, workers ...dispatchWorker) {
	f.t.Helper()
	for _, w := range workers {
		if _, err := f.h.db.Exec("INSERT INTO hub_auth_worker_grants(member_id,worker_id) VALUES (?,?)", member, w.ID); err != nil {
			f.t.Fatal(err)
		}
	}
}

// createSession starts a session on worker through the member account API,
// exactly as a terminal signed in to the Hub does.
func (f *dispatchFixture) createSession(worker dispatchWorker, cli string) string {
	f.t.Helper()
	raw := f.api(http.MethodPost, "/api/account/nodes/"+worker.ID+"/api/sessions", cli, `{"model_id":""}`, http.StatusOK)
	var created struct {
		ID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(raw), &created); err != nil || created.ID == "" {
		f.t.Fatalf("creating session: %s", raw)
	}
	return created.ID
}

// api sends one request to the Hub over TLS and checks the status.
func (f *dispatchFixture) api(method, path, bearer, body string, want int) string {
	f.t.Helper()
	status, raw := f.call(method, path, bearer, body)
	if status != want {
		f.t.Fatalf("%s %s got %d, want %d: %s", method, path, status, want, raw)
	}
	return raw
}

func (f *dispatchFixture) call(method, path, bearer, body string) (int, string) {
	f.t.Helper()
	req, err := http.NewRequestWithContext(f.ctx, method, f.url+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

// client returns worker's own Hub client, as the worker role builds it.
func (f *dispatchFixture) client(worker dispatchWorker) *NodeClient {
	return NewEnrolledNodeClient(f.url, worker.Credential, "local-"+worker.Name)
}

// recorded returns the Hub's record of a session on worker.
func (f *dispatchFixture) recorded(workerID, id string) (member, model, title, from string, depth int) {
	f.t.Helper()
	err := f.h.db.QueryRow(`SELECT member_id,model,title,dispatched_from,dispatch_depth FROM hub_auth_sessions
 WHERE worker_id=? AND id=?`, workerID, id).Scan(&member, &model, &title, &from, &depth)
	if err != nil {
		f.t.Fatalf("session %s on %s is not recorded: %v", id, workerID, err)
	}
	return member, model, title, from, depth
}
