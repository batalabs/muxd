// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
)

// slowStopProvider answers its first call only after it is canceled, and
// then takes stopDelay to return, like a tool that is slow to notice a
// cancel. Later calls answer at once.
type slowStopProvider struct {
	calls     atomic.Int32
	started   chan struct{}
	stopDelay time.Duration
}

func (p *slowStopProvider) Name() string { return "stub-slow-stop" }
func (p *slowStopProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (p *slowStopProvider) StreamMessage(
	ctx context.Context, _, _ string,
	_ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	cb provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	if p.calls.Add(1) == 1 {
		close(p.started)
		<-ctx.Done()
		time.Sleep(p.stopDelay)
		return nil, "", provider.Usage{}, ctx.Err()
	}
	if cb.OnText != nil {
		cb.OnText("second answer")
	}
	return []domain.ContentBlock{{Type: "text", Text: "second answer"}}, "end_turn", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
}

// TestCancelThenSubmitAgain runs the terminal's flow end to end over HTTP:
// start a turn, press Esc (cancel) while it runs, and send the next message
// right away. The next message must run, not fail with "another submission
// is active for this session".
func TestCancelThenSubmitAgain(t *testing.T) {
	tests := []struct {
		name       string
		cancelWait time.Duration // 0 = the real limit, which outlasts stopDelay
		wantStatus string
	}{
		{"cancel waits until the turn has stopped", 0, "canceled"},
		{"a turn slower than the cancel wait is waited for by the next submit", 50 * time.Millisecond, "stopping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, st := newTestServer(t)
			srv.cancelWaitOverride = tt.cancelWait
			slow := &slowStopProvider{started: make(chan struct{}), stopDelay: 600 * time.Millisecond}
			srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, s *store.Store, sess *domain.Session, _ provider.Provider) *agent.Service {
				return agent.NewService(apiKey, modelID, modelLabel, s, sess, slow)
			})
			mux := http.NewServeMux()
			srv.registerRoutes(mux)
			web := httptest.NewServer(mux)
			t.Cleanup(web.Close)

			client := &DaemonClient{baseURL: web.URL, httpClient: &http.Client{Timeout: 15 * time.Second}}
			client.SetAuthToken(srv.AuthToken())
			sess, err := st.CreateSession(t.TempDir(), "model-a")
			if err != nil {
				t.Fatal(err)
			}

			first := make(chan error, 1)
			go func() { first <- client.Submit(sess.ID, "first", nil, "", func(SSEEvent) {}) }()
			select {
			case <-slow.started:
			case <-time.After(10 * time.Second):
				t.Fatal("the first turn never reached the model")
			}

			status := cancelStatus(t, client, web.URL, srv.AuthToken(), sess.ID)
			if status != tt.wantStatus {
				t.Fatalf("cancel status = %q, want %q", status, tt.wantStatus)
			}

			var answer strings.Builder
			err = client.Submit(sess.ID, "status", nil, "", func(ev SSEEvent) { answer.WriteString(ev.DeltaText) })
			if err != nil {
				t.Fatalf("the message after cancel failed: %v", err)
			}
			if !strings.Contains(answer.String(), "second answer") {
				t.Fatalf("the message after cancel did not run; streamed %q", answer.String())
			}
			<-first
		})
	}
}

// cancelStatus posts a cancel and returns the worker's status word.
func cancelStatus(t *testing.T, client *DaemonClient, base, token, sessionID string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/sessions/"+sessionID+"/cancel", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Status string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body.Status
}

// Without either wait, the old failure comes back, now with a plain message.
// This proves the test above exercises the race the waits fix.
func TestCancelThenSubmitAgain_WithoutWaitingReportsBusy(t *testing.T) {
	srv, st := newTestServer(t)
	srv.cancelWaitOverride = time.Millisecond
	slow := &slowStopProvider{started: make(chan struct{}), stopDelay: 800 * time.Millisecond}
	srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, s *store.Store, sess *domain.Session, _ provider.Provider) *agent.Service {
		return agent.NewService(apiKey, modelID, modelLabel, s, sess, slow)
	})
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	web := httptest.NewServer(mux)
	t.Cleanup(web.Close)
	client := &DaemonClient{baseURL: web.URL, httpClient: &http.Client{Timeout: 15 * time.Second}, busyWaitOverride: time.Millisecond}
	client.SetAuthToken(srv.AuthToken())
	sess, err := st.CreateSession(t.TempDir(), "model-a")
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- client.Submit(sess.ID, "first", nil, "", func(SSEEvent) {}) }()
	<-slow.started
	if status := cancelStatus(t, client, web.URL, srv.AuthToken(), sess.ID); status != "stopping" {
		t.Fatalf("cancel status = %q, want stopping", status)
	}
	err = client.Submit(sess.ID, "status", nil, "", func(SSEEvent) {})
	if err == nil || !strings.Contains(err.Error(), "still stopping") {
		t.Fatalf("err = %v, want the still-stopping message", err)
	}
	<-first
}
