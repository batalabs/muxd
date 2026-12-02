// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

const (
	aliceOnline  = "a1111111-1111-4111-8111-111111111111"
	aliceOffline = "a2222222-2222-4222-8222-222222222222"
	bobOnline    = "b3333333-3333-4333-8333-333333333333"
	ownerOnline  = "c4444444-4444-4444-8444-444444444444"
	// localSession is on the online worker with no Hub record, as a
	// session started in a terminal on the worker's machine is.
	localSession = "d5555555-5555-4555-8555-555555555555"
)

// sessionsFixture is a shared Hub with an online and an offline worker, an
// owner and two members, and one or two sessions each.
type sessionsFixture struct {
	h               *Hub
	routes          *http.ServeMux
	online, offline *Node
	cookies         map[string]string
	transcript      string
	// running and events are what the worker reports for aliceOnline's
	// status and event stream.
	running bool
	events  string
	// writes records the renames and deletes the worker received.
	writesMu sync.Mutex
	writes   []string
}

// workerWrites returns the renames and deletes the worker received so far.
func (f *sessionsFixture) workerWrites() []string {
	f.writesMu.Lock()
	defer f.writesMu.Unlock()
	return slices.Clone(f.writes)
}

func newSessionsFixture(t *testing.T) *sessionsFixture {
	t.Helper()
	ctx := context.Background()
	db := openIdentityTestDB(t)
	f := &sessionsFixture{h: NewHub(db, nil, nil, "sessions-fixture"), routes: http.NewServeMux(), cookies: map[string]string{}}
	f.h.accounts = &hubAccounts{origin: "https://hub.example", host: "hub.example", issuer: "https://issuer.example"}
	f.h.registerRoutes(f.routes)
	f.transcript = `[{"Role":"user","Content":"first question"}]`
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer worker-fixture" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if (r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/title")) || r.Method == http.MethodDelete {
			body, _ := io.ReadAll(r.Body)
			f.writesMu.Lock()
			f.writes = append(f.writes, r.Method+" "+r.URL.Path+" "+string(body))
			f.writesMu.Unlock()
			writeHubJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
		later := time.Now().Add(time.Hour)
		switch r.URL.Path {
		case "/api/sessions":
			writeHubJSON(w, http.StatusOK, []domain.Session{
				{ID: aliceOnline, Title: "Worker title", InputTokens: 1200, OutputTokens: 300, MessageCount: 4, UpdatedAt: later},
				{ID: bobOnline, InputTokens: 9, OutputTokens: 9, MessageCount: 1},
				{ID: localSession, ProjectPath: "/projects/alpha", Title: "Terminal work", Model: "test-model", InputTokens: 1},
			})
		case "/api/sessions/" + aliceOnline:
			writeHubJSON(w, http.StatusOK, domain.Session{ID: aliceOnline, InputTokens: 1200, OutputTokens: 300, MessageCount: 4})
		case "/api/sessions/" + aliceOnline + "/messages", "/api/sessions/" + localSession + "/messages":
			_, _ = w.Write([]byte(f.transcript))
		case "/api/sessions/" + aliceOnline + "/status":
			writeHubJSON(w, http.StatusOK, map[string]any{"session_id": aliceOnline, "agent_running": f.running})
		case "/api/sessions/" + aliceOnline + "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(f.events))
		case "/api/sessions/" + localSession:
			writeHubJSON(w, http.StatusOK, domain.Session{ID: localSession, ProjectPath: "/projects/alpha", Title: "Terminal work", Model: "test-model", InputTokens: 1})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	f.h.toWorkers = backend.Client().Transport.(*http.Transport)
	now := time.Now()
	enroll := func(name string) *Node {
		invite, err := issueWorkerInvitation(ctx, db, backend.URL, now)
		if err != nil {
			t.Fatal(err)
		}
		device, _, err := enrollWorker(ctx, db, invite.secret, name, now)
		if err != nil {
			t.Fatal(err)
		}
		node := &Node{ID: device.workerID, Name: name, Status: StatusOnline, Endpoint: backend.URL, Workspace: "/projects/" + name, Model: "test-model", Token: "worker-fixture"}
		f.h.nodes[node.ID] = node
		return node
	}
	f.online, f.offline = enroll("alpha"), enroll("beta")
	f.offline.Status = StatusOffline
	if _, err := db.Exec("INSERT INTO hub_hosted_models (id,label,provider,upstream_model) VALUES ('fast','Fast hosted','openai','gpt-fixture')"); err != nil {
		t.Fatal(err)
	}
	members := map[string]string{}
	for _, m := range []struct{ name, role string }{{"owner", "owner"}, {"alice", "member"}, {"bob", "member"}} {
		id, err := admitHubMember(ctx, db, f.h.accounts.issuer, m.name, m.role)
		if err != nil {
			t.Fatal(err)
		}
		members[m.name] = id
		_, cookie, err := issueMemberDevice(ctx, db, id, browserDevice, m.name+" browser", now)
		if err != nil {
			t.Fatal(err)
		}
		f.cookies[m.name] = cookie
		for _, node := range []*Node{f.online, f.offline} {
			if _, err := db.Exec("INSERT INTO hub_auth_worker_grants (member_id,worker_id) VALUES (?,?)", id, node.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	record := func(node *Node, member, id, model string, age time.Duration) {
		at := now.Add(-age).UnixMilli()
		if _, err := db.Exec(`INSERT INTO hub_auth_sessions (worker_id,id,member_id,workspace,model,title,created_at,updated_at) VALUES (?,?,?,?,?,'',?,?)`,
			node.ID, id, members[member], node.Workspace, model, at, at); err != nil {
			t.Fatal(err)
		}
	}
	record(f.online, "alice", aliceOnline, "test-model", 2*time.Hour)
	record(f.offline, "alice", aliceOffline, "hub:fast", time.Minute)
	record(f.online, "bob", bobOnline, "test-model", time.Minute)
	record(f.online, "owner", ownerOnline, "test-model", time.Minute)
	return f
}

func (f *sessionsFixture) get(t *testing.T, member, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, f.h.accounts.origin+path, nil)
	req.AddCookie(&http.Cookie{Name: accountCookie, Value: f.cookies[member]})
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	f.routes.ServeHTTP(rec, req)
	return rec
}

func (f *sessionsFixture) page(t *testing.T, member string) accountPlacementPage {
	t.Helper()
	rec := f.get(t, member, "/access/sessions")
	var page accountPlacementPage
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /access/sessions as %s = %d", member, rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestAccountSessionsPage_ListsOnlyOwnSessions(t *testing.T) {
	f := newSessionsFixture(t)
	tests := []struct {
		member string
		want   []string
	}{
		{"alice", []string{aliceOnline, aliceOffline}},
		{"bob", []string{bobOnline}},
		{"owner", []string{ownerOnline}},
	}
	for _, tc := range tests {
		t.Run("lists only the sessions "+tc.member+" opened", func(t *testing.T) {
			page := f.page(t, tc.member)
			var got []string
			for _, row := range page.Sessions {
				got = append(got, row.ID)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("sessions = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAccountSessionsPage_EnrichesFromOnlineWorkers(t *testing.T) {
	f := newSessionsFixture(t)
	page := f.page(t, "alice")
	if page.Page != "account_sessions" || len(page.Workers) != 2 || len(page.Models[f.online.ID]) == 0 || page.Models[f.offline.ID] != nil {
		t.Fatalf("page data = %+v", page)
	}
	byID := map[string]accountSessionRow{}
	for _, row := range page.Sessions {
		byID[row.ID] = row
	}
	t.Run("joins the worker's counts by session id", func(t *testing.T) {
		row := byID[aliceOnline]
		if !row.Stats || row.InputTokens != 1200 || row.OutputTokens != 300 || row.MessageCount != 4 || row.Title != "Worker title" ||
			!row.WorkerOnline || row.WorkerName != "alpha" || row.ModelLabel != "test-model" {
			t.Fatalf("online row = %+v", row)
		}
	})
	t.Run("the worker's newer activity sorts first", func(t *testing.T) {
		if page.Sessions[0].ID != aliceOnline {
			t.Fatalf("first session = %s, want %s", page.Sessions[0].ID, aliceOnline)
		}
	})
	t.Run("an offline worker's session shows without stats", func(t *testing.T) {
		row := byID[aliceOffline]
		if row.Stats || row.WorkerOnline || row.InputTokens != 0 || row.ModelLabel != "Fast hosted" || row.Workspace != "/projects/beta" {
			t.Fatalf("offline row = %+v", row)
		}
	})
}

func TestAccountSessionsPage_RevokedWorkerHidesItsSessions(t *testing.T) {
	f := newSessionsFixture(t)
	if _, err := f.h.db.Exec("DELETE FROM hub_auth_worker_grants WHERE worker_id = ?", f.offline.ID); err != nil {
		t.Fatal(err)
	}
	for _, row := range f.page(t, "alice").Sessions {
		if row.WorkerID == f.offline.ID {
			t.Fatal("listed a session on a worker the member can no longer use")
		}
	}
}

func TestAccountSessionDetail(t *testing.T) {
	f := newSessionsFixture(t)
	path := func(node *Node, id string) string { return "/access/sessions/" + node.ID + "/" + id }
	t.Run("returns 404 for another member's session", func(t *testing.T) {
		for _, member := range []string{"bob", "owner"} {
			if rec := f.get(t, member, path(f.online, aliceOnline)); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "question") {
				t.Fatalf("%s reading alice's session = %d", member, rec.Code)
			}
		}
	})
	t.Run("returns 404 for a session on the wrong worker or an invalid id", func(t *testing.T) {
		for _, p := range []string{path(f.offline, aliceOnline), path(f.online, aliceOnline[:8]), "/access/sessions/unknown/" + aliceOnline} {
			if rec := f.get(t, "alice", p); rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404", p, rec.Code)
			}
		}
	})
	t.Run("an offline worker's session has details and no preview", func(t *testing.T) {
		var detail accountSessionDetail
		rec := f.get(t, "alice", path(f.offline, aliceOffline))
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status %d: %v", rec.Code, err)
		}
		if detail.Session.ID != aliceOffline || detail.Session.ModelLabel != "Fast hosted" || detail.PreviewError != previewOffline || len(detail.Preview) != 0 {
			t.Fatalf("detail = %+v", detail)
		}
	})
	t.Run("previews the last messages as text only, truncated", func(t *testing.T) {
		long := strings.Repeat("é", previewChars+50)
		var msgs []string
		for i := range 8 {
			msgs = append(msgs, `{"Role":"user","Content":"message `+string(rune('0'+i))+`"}`)
		}
		msgs = append(msgs,
			`{"Role":"assistant","Blocks":[{"type":"text","text":"`+long+`"},{"type":"tool_use","tool_name":"bash","tool_input":{"command":"secret-tool-input"}}]}`,
			`{"Role":"user","Blocks":[{"type":"tool_result","tool_result":"secret-tool-output"}]}`,
			`{"Role":"assistant","Blocks":[{"type":"thinking","text":"secret-thinking"}]}`)
		f.transcript = "[" + strings.Join(msgs, ",") + "]"
		rec := f.get(t, "alice", path(f.online, aliceOnline))
		body := rec.Body.String()
		var detail accountSessionDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status %d: %v", rec.Code, err)
		}
		for _, secret := range []string{"secret-tool-input", "secret-tool-output", "secret-thinking", "tool_use"} {
			if strings.Contains(body, secret) {
				t.Fatalf("preview leaked %q", secret)
			}
		}
		if len(detail.Preview) != previewMessages || detail.Preview[0].Text != "message 3" {
			t.Fatalf("preview = %+v", detail.Preview)
		}
		last := detail.Preview[previewMessages-1]
		if last.Role != "assistant" || !last.Truncated || len([]rune(last.Text)) != previewChars+1 {
			t.Fatalf("last preview = %+v", last)
		}
		if !detail.Session.Stats || detail.Session.InputTokens != 1200 {
			t.Fatalf("detail stats = %+v", detail.Session)
		}
	})
}

func TestPreviewOf(t *testing.T) {
	tests := []struct {
		name string
		msg  domain.TranscriptMessage
		ok   bool
		want string
	}{
		{"keeps plain content", domain.TranscriptMessage{Role: "user", Content: " hi "}, true, "hi"},
		{"skips tool results", domain.TranscriptMessage{Role: "user", Blocks: []domain.ContentBlock{{Type: "tool_result", ToolResult: "x"}}}, false, ""},
		{"skips system messages", domain.TranscriptMessage{Role: "system", Content: "rules"}, false, ""},
		{"joins text blocks only", domain.TranscriptMessage{Role: "assistant", Blocks: []domain.ContentBlock{{Type: "text", Text: "a"}, {Type: "tool_use", ToolName: "bash"}, {Type: "text", Text: "b"}}}, true, "a\nb"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := previewOf(tc.msg)
			if ok != tc.ok || got.Text != tc.want {
				t.Fatalf("previewOf = %+v, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTranscriptPreview(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    int
		wantErr bool
	}{
		{"a session with no messages answers null", "null", 0, false},
		{"an empty list", "[]", 0, false},
		{"keeps text messages", `[{"Role":"user","Content":"a"},{"Role":"assistant","Content":"b"}]`, 2, false},
		{"refuses an object", `{"error":"x"}`, 0, true},
		{"refuses a cut-off list", `[{"Role":"user","Content":"a"`, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := transcriptPreview(strings.NewReader(tc.body))
			if (err != nil) != tc.wantErr || len(got) != tc.want {
				t.Fatalf("transcriptPreview = %v, %v; want %d messages, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
