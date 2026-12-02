// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestWorkerDispatchAuthorization(t *testing.T) {
	f := newDispatchFixture(t)
	deep := domain.NewUUID()
	if err := f.h.recordAccountSession(f.ctx, f.alpha.node, hubDevice{memberID: f.member}, deep, f.nativeModel,
		sessionOrigin{depth: 1, from: f.bravo.ID}); err != nil {
		t.Fatal(err)
	}
	body := func(session, target, prompt, model string) string {
		raw, _ := json.Marshal(DispatchRequest{Session: session, Target: target, Prompt: prompt, Model: model})
		return string(raw)
	}
	tests := []struct {
		name    string
		bearer  string
		body    string
		setup   func(t *testing.T)
		status  int
		message string
	}{
		{name: "refuses a wrong worker credential", bearer: "not-a-worker-credential",
			body: body(f.memberSession, "bravo", "hi", ""), status: http.StatusUnauthorized, message: "Worker sign-in required"},
		{name: "refuses a member terminal credential", bearer: f.memberCLI,
			body: body(f.memberSession, "bravo", "hi", ""), status: http.StatusUnauthorized, message: "Worker sign-in required"},
		{name: "requires a session", bearer: f.alpha.Credential,
			body: body("", "bravo", "hi", ""), status: http.StatusBadRequest, message: "session ID is required"},
		{name: "refuses a session not on record for that worker", bearer: f.bravo.Credential,
			body: body(f.memberSession, "delta", "hi", ""), status: http.StatusForbidden, message: "not started through the Hub"},
		{name: "acts for the session owner, not another member", bearer: f.alpha.Credential,
			body: body(f.otherSession, "bravo", "hi", ""), status: http.StatusNotFound, message: "No worker named bravo"},
		{name: "refuses a target not granted to the owner", bearer: f.alpha.Credential,
			body: body(f.memberSession, "charlie", "hi", ""), status: http.StatusNotFound, message: "No worker named charlie"},
		{name: "refuses an offline target", bearer: f.alpha.Credential,
			body: body(f.memberSession, "delta", "hi", ""), status: http.StatusServiceUnavailable, message: "delta is offline"},
		{name: "refuses the caller as target", bearer: f.alpha.Credential,
			body: body(f.memberSession, "alpha", "hi", ""), status: http.StatusBadRequest, message: "cannot dispatch to itself"},
		{name: "refuses an unknown hosted model", bearer: f.alpha.Credential,
			body: body(f.memberSession, "bravo", "hi", domain.NewUUID()), status: http.StatusConflict, message: "Hosted model does not exist"},
		{name: "refuses a model the target cannot run", bearer: f.alpha.Credential,
			body: body(f.memberSession, "bravo", "hi", "someone-elses-model"), status: http.StatusConflict, message: "compatible worker model"},
		{name: "refuses a dispatched session dispatching again", bearer: f.alpha.Credential,
			body: body(deep, "bravo", "hi", ""), status: http.StatusForbidden, message: "cannot dispatch again"},
		{name: "refuses past the owner's concurrency cap", bearer: f.alpha.Credential,
			body: body(f.memberSession, "bravo", "hi", ""), status: http.StatusTooManyRequests, message: "dispatches running",
			setup: func(t *testing.T) {
				for range maxMemberDispatches {
					f.h.dispatches.acquire(f.member)
				}
				t.Cleanup(func() {
					for range maxMemberDispatches {
						f.h.dispatches.release(f.member)
					}
				})
			}},
		{name: "refuses an oversized body", bearer: f.alpha.Credential,
			body: body(f.memberSession, "bravo", strings.Repeat("x", maxDispatchBody), ""), status: http.StatusRequestEntityTooLarge, message: "too large"},
		{name: "refuses an oversized prompt", bearer: f.alpha.Credential,
			body: body(f.memberSession, "bravo", strings.Repeat("x", maxDispatchPrompt+1), ""), status: http.StatusRequestEntityTooLarge, message: "longer than"},
		{name: "requires a prompt", bearer: f.alpha.Credential,
			body: body(f.memberSession, "bravo", "  ", ""), status: http.StatusBadRequest, message: "prompt is required"},
		{name: "refuses invalid JSON", bearer: f.alpha.Credential, body: "{", status: http.StatusBadRequest, message: "Invalid dispatch request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t)
			}
			status, raw := f.call(http.MethodPost, "/api/worker/dispatch", tt.bearer, tt.body)
			if status != tt.status || !strings.Contains(raw, tt.message) {
				t.Fatalf("got %d %q, want %d containing %q", status, raw, tt.status, tt.message)
			}
		})
	}
	if calls := f.workerModel.calls.Load(); calls != 0 {
		t.Fatalf("a refused dispatch reached a model %d time(s)", calls)
	}
	var count int
	if err := f.h.db.QueryRow("SELECT count(*) FROM hub_auth_sessions WHERE dispatch_depth > 0 AND id <> ?", deep).Scan(&count); err != nil || count != 0 {
		t.Fatalf("a refused dispatch recorded %d session(s): %v", count, err)
	}
}

func TestWorkerDispatchRunsOnTargetForSessionOwner(t *testing.T) {
	f := newDispatchFixture(t)
	result, err := f.client(f.alpha).Dispatch(f.ctx, DispatchRequest{Session: f.memberSession, Target: "BRAVO", Prompt: "run the tests"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DispatchCompleted || result.WorkerID != f.bravo.ID || result.Worker != "bravo" ||
		result.Text != "echo: run the tests via native-model" || result.Model != f.nativeModel {
		t.Fatalf("result = %+v", result)
	}
	member, model, title, from, depth := f.recorded(f.bravo.ID, result.SessionID)
	if member != f.member || model != f.nativeModel || from != f.alpha.ID || depth != 1 || title != "Dispatched from alpha: run the tests" {
		t.Fatalf("record member=%s model=%s from=%s depth=%d title=%q", member, model, from, depth, title)
	}
	sessions, err := f.h.listPinnedSessions(f.ctx, f.bravo.ID, f.member, 10)
	if err != nil || len(sessions) != 1 || sessions[0].ID != result.SessionID || sessions[0].Title != title {
		t.Fatalf("the dispatched session is not in the owner's sessions: %+v %v", sessions, err)
	}
	// The owner can open it like any session they started.
	raw := f.api(http.MethodGet, "/api/account/nodes/"+f.bravo.ID+"/api/sessions/"+result.SessionID+"/messages", f.memberCLI, "", http.StatusOK)
	if !strings.Contains(raw, "run the tests") {
		t.Fatalf("owner cannot read the dispatched session: %s", raw)
	}
	f.api(http.MethodGet, "/api/account/nodes/"+f.bravo.ID+"/api/sessions/"+result.SessionID, f.otherCLI, "", http.StatusNotFound)

	_, err = f.client(f.bravo).Dispatch(f.ctx, DispatchRequest{Session: result.SessionID, Target: "alpha", Prompt: "and back"})
	var refusal *HubRefusalError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusForbidden || !strings.Contains(refusal.Message, "cannot dispatch again") {
		t.Fatalf("a dispatched session dispatched again: %v", err)
	}
	if f.h.dispatches.active[f.member] != 0 {
		t.Fatal("the concurrency slot was not released")
	}
}

func TestWorkerDispatchHostedModelUsesInferenceGrant(t *testing.T) {
	f := newDispatchFixture(t)
	result, err := f.client(f.alpha).Dispatch(f.ctx, DispatchRequest{Session: f.memberSession, Target: f.bravo.ID,
		Prompt: "use the Hub model", Model: f.hostedModelID})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DispatchCompleted || result.Text != "echo: use the Hub model via upstream-model" {
		t.Fatalf("result = %+v", result)
	}
	if f.hostedUpstream.calls.Load() != 1 || f.workerModel.calls.Load() != 0 {
		t.Fatalf("hosted calls %d, worker model calls %d", f.hostedUpstream.calls.Load(), f.workerModel.calls.Load())
	}
	if _, model, _, _, _ := f.recorded(f.bravo.ID, result.SessionID); model != provider.HostedModelPrefix+f.hostedModelID {
		t.Fatalf("session model %q", model)
	}
}

func TestWorkerDispatchStopsAtApproval(t *testing.T) {
	f := newDispatchFixture(t)
	result, err := f.client(f.alpha).Dispatch(f.ctx, DispatchRequest{Session: f.memberSession, Target: "bravo", Prompt: "needs approval"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DispatchWaiting || !strings.Contains(result.AskPrompt, "bash") || !strings.Contains(result.AskPrompt, "echo approved") {
		t.Fatalf("result = %+v", result)
	}
	// The owner can still reach the waiting session, then stop it.
	f.api(http.MethodPost, "/api/account/nodes/"+f.bravo.ID+"/api/sessions/"+result.SessionID+"/cancel", f.memberCLI, "{}", http.StatusOK)
}

func TestWorkerPeersListsOwnersOtherWorkers(t *testing.T) {
	f := newDispatchFixture(t)
	peers, err := f.client(f.alpha).Peers(f.ctx, f.memberSession)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]PeerWorker{}
	for _, p := range peers {
		got[p.Name] = p
	}
	if len(peers) != 2 || got["bravo"].Status != "online" || got["delta"].Status != "offline" {
		t.Fatalf("peers = %+v", peers)
	}
	bravo := got["bravo"]
	if strings.Join(bravo.Models, ",") != f.nativeModel+","+f.hostedModelID || bravo.Platform != "linux" || len(bravo.Tools) != 2 {
		t.Fatalf("bravo = %+v", bravo)
	}
	if len(got["delta"].Models) != 0 {
		t.Fatal("an offline worker offered models")
	}
	otherPeers, err := f.client(f.alpha).Peers(f.ctx, f.otherSession)
	if err != nil || len(otherPeers) != 1 || otherPeers[0].Name != "charlie" {
		t.Fatalf("other member's peers = %+v, %v", otherPeers, err)
	}
	for _, tt := range []struct {
		name, bearer, session string
		status                int
	}{
		{"refuses a wrong credential", "bogus", f.memberSession, http.StatusUnauthorized},
		{"refuses a session on another worker", f.bravo.Credential, f.memberSession, http.StatusForbidden},
		{"requires a session", f.alpha.Credential, "", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f.api(http.MethodGet, "/api/worker/peers?session="+tt.session, tt.bearer, "", tt.status)
		})
	}
}
