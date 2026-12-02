// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/agent"

	_ "modernc.org/sqlite"
)

func TestCancelNoAgent(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/cancel", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for no agent, got %d", w.Code)
	}
}

func TestSubmitEmptyText(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	body, _ := json.Marshal(map[string]string{"text": ""})
	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/submit", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestAskResponseUnknownID(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	body, _ := json.Marshal(map[string]string{
		"ask_id": "nonexistent",
		"answer": "test",
	})
	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/ask-response", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestHandleSubmit_invalidBody(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/submit", strings.NewReader("bad json"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleSubmit_noAgentFactory(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")
	// No agent factory set → getOrCreateAgent should fail

	body, _ := json.Marshal(map[string]string{"text": "hello"})
	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/submit", bytes.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHandleAskResponse_invalidBody(t *testing.T) {
	srv, st := newTestServer(t)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	sess, _ := st.CreateSession("/tmp/test", "model-a")

	req := newAuthedRequest(srv, "POST", "/api/sessions/"+sess.ID+"/ask-response", strings.NewReader("bad"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestBroadcastEventFor(t *testing.T) {
	tests := []struct {
		name     string
		evt      agent.Event
		wantType string
		wantOK   bool
	}{
		{"delta", agent.Event{Kind: agent.EventDelta, DeltaText: "hi"}, "delta", true},
		{"thinking delta", agent.Event{Kind: agent.EventThinkingDelta, ThinkingText: "hm"}, "thinking_delta", true},
		{"tool start", agent.Event{Kind: agent.EventToolStart, ToolName: "bash"}, "tool_start", true},
		{"tool done", agent.Event{Kind: agent.EventToolDone, ToolName: "bash"}, "tool_done", true},
		{"stream done", agent.Event{Kind: agent.EventStreamDone}, "stream_done", true},
		{"retrying", agent.Event{Kind: agent.EventRetrying}, "retrying", true},
		{"turn done", agent.Event{Kind: agent.EventTurnDone}, "turn_done", true},
		{"compacted", agent.Event{Kind: agent.EventCompacted}, "compacted", true},
		{"titled", agent.Event{Kind: agent.EventTitled, NewTitle: "t"}, "titled", true},
		{"ask user needs server state", agent.Event{Kind: agent.EventAskUser}, "", false},
		{"error needs server state", agent.Event{Kind: agent.EventError}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := broadcastEventFor(tc.evt)
			if ok != tc.wantOK || got.Type != tc.wantType {
				t.Fatalf("broadcastEventFor = (%q, %v), want (%q, %v)", got.Type, ok, tc.wantType, tc.wantOK)
			}
		})
	}
}

func TestSubmitBlocks(t *testing.T) {
	tests := []struct {
		name      string
		req       submitRequest
		wantTypes []string
	}{
		{"image then text", submitRequest{Text: " look ", Images: []submitImage{{MediaType: "image/png", Data: "AA=="}}}, []string{"image", "text"}},
		{"pdf becomes document", submitRequest{Images: []submitImage{{MediaType: "application/pdf", Data: "bm90LWEtcGRm"}}}, []string{"document"}},
		{"blank text is dropped", submitRequest{Text: "  ", Images: []submitImage{{MediaType: "image/jpeg"}}}, []string{"image"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			blocks := submitBlocks(tc.req)
			if len(blocks) != len(tc.wantTypes) {
				t.Fatalf("got %d blocks, want %d", len(blocks), len(tc.wantTypes))
			}
			for i, want := range tc.wantTypes {
				if blocks[i].Type != want {
					t.Errorf("block %d type = %q, want %q", i, blocks[i].Type, want)
				}
			}
			if last := blocks[len(blocks)-1]; last.Type == "text" && last.Text != strings.TrimSpace(tc.req.Text) {
				t.Errorf("text block = %q, want trimmed prompt", last.Text)
			}
		})
	}
}

func TestReplayEvents(t *testing.T) {
	tests := []struct {
		name     string
		events   []BroadcastEvent
		wantDone bool
		wantN    int
	}{
		{"no events", nil, false, 0},
		{"stops at done", []BroadcastEvent{{Type: "delta"}, {Type: "done"}, {Type: "delta"}}, true, 2},
		{"running turn", []BroadcastEvent{{Type: "delta"}, {Type: "tool_start"}}, false, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			if got := replayEvents(w, w, tc.events); got != tc.wantDone {
				t.Fatalf("replayEvents done = %v, want %v", got, tc.wantDone)
			}
			if n := strings.Count(w.Body.String(), "event: "); n != tc.wantN {
				t.Fatalf("wrote %d events, want %d", n, tc.wantN)
			}
		})
	}
}
