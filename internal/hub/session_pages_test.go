// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func memberSessionPath(node *Node, id, suffix string) string {
	return "/access/sessions/" + node.ID + "/" + id + suffix
}

// stream runs a live events request for d and returns what was written.
func (f *sessionsFixture) stream(t *testing.T, member, path string, d time.Duration) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, f.h.accounts.origin+path, nil)
	req.AddCookie(&http.Cookie{Name: accountCookie, Value: f.cookies[member]})
	rec := httptest.NewRecorder()
	f.routes.ServeHTTP(rec, req)
	return rec
}

func TestAccountSessionDetail_TimesAndRunning(t *testing.T) {
	f := newSessionsFixture(t)
	f.running = true
	f.transcript = `[{"Role":"user","Content":"hello","created_at":"2026-11-30T10:00:00Z"},{"Role":"assistant","Content":"from an older worker"}]`
	var detail accountSessionDetail
	rec := f.get(t, "alice", memberSessionPath(f.online, aliceOnline, ""))
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %v", rec.Code, err)
	}
	if !detail.Running {
		t.Error("running = false, want the worker's agent_running")
	}
	if len(detail.Preview) != 2 || !detail.Preview[0].At.Equal(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)) || !detail.Preview[1].At.IsZero() {
		t.Fatalf("preview = %+v, want the first message's time and none for the second", detail.Preview)
	}
	if strings.Contains(rec.Body.String(), `"at":"0001`) {
		t.Fatal("an unknown time was sent as the zero time")
	}
}

func TestAccountSessionMessages(t *testing.T) {
	f := newSessionsFixture(t)
	f.transcript = `[{"Role":"user","Content":"first","created_at":"2026-11-30T10:00:00Z"},` +
		`{"Role":"assistant","Blocks":[{"type":"text","text":"running it"},{"type":"tool_use","tool_use_id":"t1","tool_name":"bash","tool_input":{"command":"go test ./..."}}]},` +
		`{"Role":"user","Blocks":[{"type":"tool_result","tool_use_id":"t1","tool_result":"ok"}]}]`
	t.Run("returns 404 for another member's session, whatever their role", func(t *testing.T) {
		for _, member := range []string{"bob", "owner"} {
			if rec := f.get(t, member, memberSessionPath(f.online, aliceOnline, "/messages")); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "first") {
				t.Fatalf("%s reading alice's conversation = %d", member, rec.Code)
			}
		}
	})
	t.Run("returns the conversation with times and tool calls", func(t *testing.T) {
		var page sessionConversation
		rec := f.get(t, "alice", memberSessionPath(f.online, aliceOnline, "/messages"))
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status %d: %v", rec.Code, err)
		}
		if page.Total != 3 || len(page.Entries) != 3 || page.Entries[0].At.IsZero() {
			t.Fatalf("page = %+v", page)
		}
		tool := page.Entries[2].Tool
		if tool == nil || tool.Name != "bash" || tool.Summary != "go test ./..." || tool.Output != "ok" || !tool.Done {
			t.Fatalf("tool entry = %+v", page.Entries[2])
		}
	})
	t.Run("pages from the start the browser asks for", func(t *testing.T) {
		var page sessionConversation
		rec := f.get(t, "alice", memberSessionPath(f.online, aliceOnline, "/messages?start=1&limit=1"))
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.Start != 1 || page.Total != 3 || len(page.Entries) != 1 || page.Entries[0].Index != 1 {
			t.Fatalf("page = %+v, err %v", page, err)
		}
	})
	t.Run("an offline worker's session says why there is no conversation", func(t *testing.T) {
		var page sessionConversation
		rec := f.get(t, "alice", memberSessionPath(f.offline, aliceOffline, "/messages"))
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK || page.Error != conversationOffline || len(page.Entries) != 0 {
			t.Fatalf("status %d, page %+v, err %v", rec.Code, page, err)
		}
	})
}

func TestAccountSessionView(t *testing.T) {
	f := newSessionsFixture(t)
	t.Run("serves the member's own session page", func(t *testing.T) {
		var page sessionPageData
		rec := f.get(t, "alice", memberSessionPath(f.online, aliceOnline, "/view"))
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status %d: %v", rec.Code, err)
		}
		if page.Page != "session" || page.Admin || page.Session.ID != aliceOnline || page.Session.WorkerName != "alpha" {
			t.Fatalf("page = %+v", page)
		}
	})
	t.Run("returns 404 for another member's session", func(t *testing.T) {
		for _, member := range []string{"bob", "owner"} {
			if rec := f.get(t, member, memberSessionPath(f.online, aliceOnline, "/view")); rec.Code != http.StatusNotFound {
				t.Fatalf("%s opening alice's session page = %d", member, rec.Code)
			}
		}
	})
}

func TestAccountSessionEvents(t *testing.T) {
	f := newSessionsFixture(t)
	t.Run("relays a running turn's text and tool starts, not thinking or tool output", func(t *testing.T) {
		f.events = "event: status\ndata: {\"running\":true}\n\n" +
			"event: delta\ndata: {\"text\":\"Writing the report\"}\n\n" +
			"event: thinking_delta\ndata: {\"text\":\"secret-thinking\"}\n\n" +
			"event: tool_start\ndata: {\"tool_name\":\"file_write\",\"tool_input\":{\"path\":\"report.md\",\"content\":\"secret-content\"}}\n\n" +
			"event: tool_done\ndata: {\"result\":\"secret-tool-output\"}\n\n" +
			"event: done\ndata: {\"status\":\"idle\"}\n\n"
		rec := f.stream(t, "alice", memberSessionPath(f.online, aliceOnline, "/events"), 500*time.Millisecond)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
		}
		want := "event: status\ndata: {\"running\":true}\n\n" +
			"event: delta\ndata: {\"text\":\"Writing the report\"}\n\n" +
			"event: tool\ndata: {\"name\":\"file_write\",\"summary\":\"report.md\"}\n\n" +
			"event: changed\ndata: {\"running\":true}\n\nevent: status\ndata: {\"running\":false}\n\n"
		if !strings.Contains(body, want) {
			t.Fatalf("stream = %q, want it to contain %q", body, want)
		}
		for _, secret := range []string{"secret", "thinking", "tool_done"} {
			if strings.Contains(body, secret) {
				t.Fatalf("stream leaked %q: %q", secret, body)
			}
		}
	})
	t.Run("an idle session sends nothing, even with replayed events", func(t *testing.T) {
		f.events = "event: status\ndata: {\"running\":false}\n\nevent: stream_done\ndata: {}\n\nevent: done\ndata: {\"status\":\"idle\"}\n\n"
		rec := f.stream(t, "alice", memberSessionPath(f.online, aliceOnline, "/events"), 300*time.Millisecond)
		if strings.Contains(rec.Body.String(), "event:") {
			t.Fatalf("idle stream = %q", rec.Body.String())
		}
	})
	t.Run("returns 404 for another member's session", func(t *testing.T) {
		for _, member := range []string{"bob", "owner"} {
			if rec := f.stream(t, member, memberSessionPath(f.online, aliceOnline, "/events"), time.Second); rec.Code != http.StatusNotFound {
				t.Fatalf("%s following alice's session = %d", member, rec.Code)
			}
		}
	})
	t.Run("refuses an offline worker's session", func(t *testing.T) {
		if rec := f.stream(t, "alice", memberSessionPath(f.offline, aliceOffline, "/events"), time.Second); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("offline stream = %d, want 503", rec.Code)
		}
	})
}

func TestLiveEventFor(t *testing.T) {
	tests := []struct {
		event   string
		running bool
		want    liveEvent
		ok      bool
	}{
		{"status", true, liveEvent{name: "status", running: true}, true},
		{"status", false, liveEvent{name: "status"}, true},
		{"stream_done", true, liveEvent{name: "changed", running: true}, true},
		{"tool_done", true, liveEvent{name: "changed", running: true}, true},
		{"titled", true, liveEvent{name: "changed", running: true}, true},
		{"done", true, liveEvent{name: "status"}, true},
		{"error", true, liveEvent{name: "status"}, true},
		{"delta", true, liveEvent{name: "delta", running: true, text: "hi"}, true},
		{"thinking_delta", true, liveEvent{}, false},
		{"tool_start", true, liveEvent{name: "tool", running: true, tool: "bash", summary: "ls"}, true},
		{"ask_user", true, liveEvent{}, false},
	}
	data := map[string]string{
		"delta": `{"text":"hi"}`, "thinking_delta": `{"text":"secret"}`,
		"tool_start": `{"tool_name":"bash","tool_input":{"command":"ls"}}`,
	}
	for _, tc := range tests {
		t.Run(tc.event+" maps to what the browser may see", func(t *testing.T) {
			got, ok := liveEventFor(tc.event, tc.running, []byte(data[tc.event]))
			if ok != tc.ok || got != tc.want {
				t.Fatalf("liveEventFor(%q) = %+v, %v; want %+v, %v", tc.event, got, ok, tc.want, tc.ok)
			}
		})
	}
}
