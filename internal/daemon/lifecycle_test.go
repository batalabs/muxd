// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
)

func TestDaemonClientCancel_status(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"ok", http.StatusOK, `{"status":"canceled"}`, ""},
		{"no active agent", http.StatusNotFound, `{"error":"no active agent for session"}`, "no active agent for session"},
		{"unauthorized", http.StatusUnauthorized, `{"error":"unauthorized"}`, "HTTP 401"},
		{"server error without JSON", http.StatusInternalServerError, `boom`, "HTTP 500"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer ts.Close()
			client := NewDaemonClient(0)
			client.SetBaseURL(ts.URL)
			err := client.Cancel("session-1")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Cancel: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Cancel error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}

// blockingProvider holds every model call until release is closed, ignoring
// cancellation, like a provider call that is slow to notice it was cancelled.
type blockingProvider struct {
	thinkingStubProvider
	started chan struct{}
	release chan struct{}
	once    *sync.Once
}

func newBlockingProvider() blockingProvider {
	return blockingProvider{started: make(chan struct{}), release: make(chan struct{}), once: &sync.Once{}}
}

func (p blockingProvider) StreamMessage(_ context.Context, _, _ string, _ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string, _ provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	p.once.Do(func() { close(p.started) })
	<-p.release
	return []domain.ContentBlock{{Type: "text", Text: "late reply"}}, "end_turn", provider.Usage{}, nil
}

// turnFixture is a session whose turn is running and blocked in the provider.
type turnFixture struct {
	srv       *Server
	st        *store.Store
	mux       *http.ServeMux
	prov      blockingProvider
	sessionID string
	submitted chan struct{} // closed when the submit request returns
}

func startBlockedTurn(t *testing.T) turnFixture {
	t.Helper()
	srv, st := newTestServer(t)
	srv.SetAgentFactory(stubAgentFactory())
	prov := newBlockingProvider()
	srv.provider = prov
	sess, err := st.CreateSession(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	f := turnFixture{srv: srv, st: st, mux: mux, prov: prov, sessionID: sess.ID, submitted: make(chan struct{})}
	go func() {
		defer close(f.submitted)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, newAuthedRequest(srv, http.MethodPost, "/api/sessions/"+sess.ID+"/submit", strings.NewReader(`{"text":"hello"}`)))
	}()
	select {
	case <-prov.started:
	case <-time.After(10 * time.Second):
		t.Fatal("turn never reached the provider")
	}
	t.Cleanup(func() {
		f.releaseOnce()
		<-f.submitted
	})
	return f
}

func (f turnFixture) releaseOnce() {
	select {
	case <-f.prov.release:
	default:
		close(f.prov.release)
	}
}

func (f turnFixture) turnActive() bool {
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	return f.srv.activeSubmissions[f.sessionID] != nil
}

func TestRestoreWorktree_refusedWhileTurnActive(t *testing.T) {
	for _, action := range []string{"undo", "redo"} {
		t.Run(action, func(t *testing.T) {
			f := startBlockedTurn(t)
			w := httptest.NewRecorder()
			f.mux.ServeHTTP(w, newAuthedRequest(f.srv, http.MethodPost, "/api/sessions/"+f.sessionID+"/"+action, nil))
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "turn is still running") {
				t.Fatalf("%s during a turn = HTTP %d %s, want 409 explaining the running turn", action, w.Code, w.Body)
			}
		})
	}
}

func TestDeleteSession_waitsForAgentToStop(t *testing.T) {
	f := startBlockedTurn(t)
	deleted := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, newAuthedRequest(f.srv, http.MethodDelete, "/api/sessions/"+f.sessionID, nil))
		deleted <- w
	}()

	select {
	case w := <-deleted:
		t.Fatalf("delete returned HTTP %d while the agent was still running: %s", w.Code, w.Body)
	case <-time.After(300 * time.Millisecond):
	}
	f.releaseOnce()

	var w *httptest.ResponseRecorder
	select {
	case w = <-deleted:
	case <-time.After(10 * time.Second):
		t.Fatal("delete did not return after the agent stopped")
	}
	if w.Code != http.StatusOK {
		t.Fatalf("delete = HTTP %d: %s", w.Code, w.Body)
	}
	if f.turnActive() {
		t.Fatal("delete returned before the turn released its state")
	}
	if _, err := f.st.GetSession(f.sessionID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("session still present after delete: %v", err)
	}
	msgs, err := f.st.GetMessages(f.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("agent wrote %d messages for the deleted session", len(msgs))
	}
}

func TestDeleteSession_refusedWhenAgentDoesNotStop(t *testing.T) {
	orig := sessionStopTimeout
	t.Cleanup(func() { sessionStopTimeout = orig })
	sessionStopTimeout = 100 * time.Millisecond

	f := startBlockedTurn(t)
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, newAuthedRequest(f.srv, http.MethodDelete, "/api/sessions/"+f.sessionID, nil))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "still stopping") {
		t.Fatalf("delete = HTTP %d %s, want 409 saying the session is still stopping", w.Code, w.Body)
	}
	if _, err := f.st.GetSession(f.sessionID); err != nil {
		t.Fatalf("session must survive a refused delete: %v", err)
	}
}

func TestClaimWorkerLock(t *testing.T) {
	first, err := claimWorkerLock()
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if _, err := claimWorkerLock(); err == nil {
		t.Fatal("a second worker claimed the profile while the first held it")
	}
	first()
	again, err := claimWorkerLock()
	if err != nil {
		t.Fatalf("claim after release: %v", err)
	}
	again()
}

func TestStart_concurrentWorkersOnlyOneRuns(t *testing.T) {
	const workers = 4
	servers := make([]*Server, workers)
	for i := range servers {
		servers[i], _ = newTestServer(t)
		servers[i].SetQuiet(true)
	}
	errs := make(chan error, workers)
	for _, srv := range servers {
		go func() { errs <- srv.Start(0) }()
	}
	// Exactly one Start keeps serving; every other one must fail fast.
	for i := 0; i < workers-1; i++ {
		select {
		case err := <-errs:
			if err == nil || !strings.Contains(err.Error(), "already running") {
				t.Fatalf("losing Start returned %v, want an already-running error", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("more than one worker is running for the same profile")
		}
	}
	winner := waitForReady(t, servers)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := winner.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	if err := <-errs; err != nil {
		t.Fatalf("winning Start: %v", err)
	}
	if _, err := ReadLockfile(); err == nil {
		t.Fatal("lockfile left behind after shutdown")
	}
}

// waitForReady returns the first server to finish starting.
func waitForReady(t *testing.T, servers []*Server) *Server {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		for _, srv := range servers {
			select {
			case <-srv.Ready():
				return srv
			default:
			}
		}
		select {
		case <-deadline:
			t.Fatal("no worker finished starting")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestStart_cleansUpWhenServeFails(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.SetQuiet(true)
	serveErr := errors.New("listener broke")
	srv.serve = func(*http.Server, net.Listener) error { return serveErr }

	if err := srv.Start(0); !errors.Is(err, serveErr) {
		t.Fatalf("Start error = %v, want %v", err, serveErr)
	}
	if _, err := ReadLockfile(); err == nil {
		t.Fatal("Start left the lockfile behind after Serve failed")
	}
	if srv.sched != nil && srv.sched.Running() {
		t.Fatal("Start left the scheduler running after Serve failed")
	}
	// The profile must be free for the next worker.
	release, err := claimWorkerLock()
	if err != nil {
		t.Fatalf("worker lock still held after Serve failed: %v", err)
	}
	release()
}
