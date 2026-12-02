// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestDispatchLimiter(t *testing.T) {
	var l dispatchLimiter
	for i := range maxMemberDispatches {
		if !l.acquire("m") {
			t.Fatalf("acquire %d refused", i)
		}
	}
	if l.acquire("m") {
		t.Fatal("acquire past the cap succeeded")
	}
	if !l.acquire("other") {
		t.Fatal("the cap is not per member")
	}
	l.release("m")
	if !l.acquire("m") {
		t.Fatal("release did not free a slot")
	}
	for range maxMemberDispatches {
		l.release("m")
	}
	l.release("other")
	if len(l.active) != 0 {
		t.Fatalf("limiter kept entries: %v", l.active)
	}
}

func TestAppendCapped(t *testing.T) {
	tests := []struct {
		name          string
		existing, add string
		wantLen       int
		wantTruncated bool
	}{
		{name: "appends within the cap", existing: "a", add: "bc", wantLen: 3},
		{name: "fills exactly to the cap", existing: strings.Repeat("a", maxDispatchOutput-2), add: "bc", wantLen: maxDispatchOutput},
		{name: "cuts at the cap", existing: strings.Repeat("a", maxDispatchOutput-1), add: "bcd", wantLen: maxDispatchOutput, wantTruncated: true},
		{name: "does not split a rune", existing: strings.Repeat("a", maxDispatchOutput-1), add: "é", wantLen: maxDispatchOutput - 1, wantTruncated: true},
		{name: "drops text once full", existing: strings.Repeat("a", maxDispatchOutput), add: "b", wantLen: maxDispatchOutput, wantTruncated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString(tt.existing)
			truncated := false
			appendCapped(&b, tt.add, &truncated)
			if b.Len() != tt.wantLen || truncated != tt.wantTruncated || !utf8.ValidString(b.String()) {
				t.Fatalf("len %d truncated %v valid %v", b.Len(), truncated, utf8.ValidString(b.String()))
			}
		})
	}
}

func TestDispatchTitle(t *testing.T) {
	tests := []struct{ name, from, prompt, want string }{
		{"collapses whitespace", "laptop", "fix\n  the   tests", "Dispatched from laptop: fix the tests"},
		{"shortens long prompts", "a", strings.Repeat("word ", 30), "Dispatched from a: " + strings.TrimSpace(strings.Repeat("word ", 12)) + "..."},
		{"keeps runes whole", "a", strings.Repeat("é", 40), "Dispatched from a: " + strings.Repeat("é", 30) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := dispatchTitle(tt.from, tt.prompt); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolvePeer(t *testing.T) {
	nodes := []*Node{{ID: "a", Name: "winner"}, {ID: "b", Name: "WINNER"}, {ID: "winner", Name: "other"}, {ID: "c", Name: "solo"}}
	tests := []struct {
		name, target, wantID string
		wantStatus           int
	}{
		{name: "an exact ID wins over names", target: "winner", wantID: "winner"},
		{name: "matches a unique name case-insensitively", target: "SOLO", wantID: "c"},
		{name: "refuses a name two workers share", target: "WiNnEr", wantStatus: http.StatusConflict},
		{name: "reports an unknown worker", target: "missing", wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, refusal := resolvePeer(nodes, tt.target)
			if tt.wantStatus != 0 {
				if refusal == nil || refusal.status != tt.wantStatus {
					t.Fatalf("refusal = %+v", refusal)
				}
				return
			}
			if refusal != nil || node.ID != tt.wantID {
				t.Fatalf("node %+v refusal %+v", node, refusal)
			}
		})
	}
}

// fakeTarget is a worker that streams the given SSE events for any submit and
// records cancel requests. With hold set it keeps the stream open.
func fakeTarget(t *testing.T, status int, events []string, hold bool) (*Node, *atomic.Int32) {
	t.Helper()
	var cancels atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer target-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			cancels.Add(1)
			return
		}
		if status != http.StatusOK {
			http.Error(w, "no", status)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			fmt.Fprint(w, e)
		}
		w.(http.Flusher).Flush()
		if hold {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(server.Close)
	return &Node{ID: "target", Name: "target", Endpoint: server.URL, Token: "target-token"}, &cancels
}

func TestRunDispatchTurn(t *testing.T) {
	delta := func(s string) string { return "event: delta\ndata: {\"text\":\"" + s + "\"}\n\n" }
	tests := []struct {
		name        string
		status      int
		events      []string
		hold        bool
		timeout     time.Duration
		wantStatus  string
		wantText    string
		wantError   string
		wantCancels int32
	}{
		{name: "collects text until done", status: http.StatusOK, events: []string{delta("hello "), delta("world"), "event: done\ndata: {}\n\n"},
			wantStatus: DispatchCompleted, wantText: "hello world"},
		{name: "reports an agent error", status: http.StatusOK, events: []string{delta("partial"), "event: error\ndata: {\"error\":\"model failed\"}\n\n", "event: done\ndata: {}\n\n"},
			wantStatus: DispatchFailed, wantText: "partial", wantError: "model failed"},
		{name: "stops at an approval request", status: http.StatusOK, hold: true,
			events:     []string{delta("checking"), "event: ask_user\ndata: {\"ask_id\":\"1\",\"prompt\":\"Allow bash?\"}\n\n"},
			wantStatus: DispatchWaiting, wantText: "checking"},
		{name: "times out and cancels the remote turn", status: http.StatusOK, hold: true, timeout: 300 * time.Millisecond,
			events: []string{delta("started")}, wantStatus: DispatchTimedOut, wantText: "started", wantError: "did not finish", wantCancels: 1},
		{name: "reports a rejected prompt", status: http.StatusConflict, wantStatus: DispatchFailed, wantError: "HTTP 409"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, cancels := fakeTarget(t, tt.status, tt.events, tt.hold)
			timeout := tt.timeout
			if timeout == 0 {
				timeout = 10 * time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			got := runDispatchTurn(ctx, &http.Client{CheckRedirect: noHubRedirect}, target, "session-1", "do it", "")
			if got.Status != tt.wantStatus || got.Text != tt.wantText || !strings.Contains(got.Error, tt.wantError) {
				t.Fatalf("result = %+v", got)
			}
			if tt.wantStatus == DispatchWaiting && got.AskPrompt != "Allow bash?" {
				t.Fatalf("ask prompt %q", got.AskPrompt)
			}
			if cancels.Load() != tt.wantCancels {
				t.Fatalf("cancel requests %d, want %d", cancels.Load(), tt.wantCancels)
			}
		})
	}
}
