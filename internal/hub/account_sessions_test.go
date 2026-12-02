// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAccountSessionPinsWorkerAndScopesEveryOperation(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	h := NewHub(db, nil, nil, "legacy-fixture")
	h.plainPages = true // this test reads the server-rendered page
	h.accounts = &hubAccounts{origin: "https://hub.example", host: "hub.example", issuer: "https://issuer.example"}
	routes := http.NewServeMux()
	h.registerRoutes(routes)
	var reached atomic.Int64
	sessionID := "f6c1f140-7e77-4594-95ff-4b0036b26942"
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if r.Header.Get("Authorization") != "Bearer worker-local-fixture" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			http.Error(w, "unscoped upstream request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Set-Cookie", "not-for-the-hub=fixture")
		if r.URL.Path == "/api/sessions" {
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["project_path"] != "/projects/workspace" {
				http.Error(w, "unapproved workspace", http.StatusBadRequest)
				return
			}
			writeHubJSON(w, http.StatusOK, map[string]string{"session_id": sessionID})
			return
		}
		if r.URL.Path == "/api/sessions/"+sessionID+"/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: fixture\n\n"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()
	priorTransport := http.DefaultTransport
	http.DefaultTransport = backend.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = priorTransport })
	now := time.Now()
	invite, err := issueWorkerInvitation(ctx, db, backend.URL, now)
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := enrollWorker(ctx, db, invite.secret, "QA Worker", now)
	if err != nil {
		t.Fatal(err)
	}
	node := &Node{ID: device.workerID, Status: StatusOnline, Endpoint: backend.URL, Workspace: "/projects/workspace", Model: "test-model", Token: "worker-local-fixture"}
	h.nodes[node.ID] = node
	admin, err := admitHubMember(ctx, db, h.accounts.issuer, "admin", "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, adminCookie, err := issueMemberDevice(ctx, db, admin, browserDevice, "admin browser", now)
	if err != nil {
		t.Fatal(err)
	}
	browserCheck := func(method, path, cookie, origin, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, h.accounts.origin+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: accountCookie, Value: cookie})
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if path == "/" {
			req.Header.Set("Accept", "application/json")
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, rec.Code, want)
		}
		return rec
	}
	workerPage := "/access/workers/" + node.ID
	browserCheck("POST", workerPage+"/grant", adminCookie, "https://unrelated.example", "subject=session-owner", http.StatusForbidden)
	browserCheck("POST", workerPage+"/grant", adminCookie, h.accounts.origin, "subject=admin", http.StatusConflict)
	browserCheck("POST", workerPage+"/grant", adminCookie, h.accounts.origin, "subject=session-owner", http.StatusSeeOther)
	issue := func(subject string) (string, string) {
		t.Helper()
		member, err := findHubMember(ctx, db, h.accounts.issuer, subject)
		if err != nil {
			t.Fatal(err)
		}
		_, secret, err := issueMemberDevice(ctx, db, member, cliDevice, "test device", now)
		if err != nil {
			t.Fatal(err)
		}
		return member, secret
	}
	owner, ownerToken := issue("session-owner")
	other, err := admitHubMember(ctx, db, h.accounts.issuer, "other-member", "member")
	if err != nil {
		t.Fatal(err)
	}
	_, otherToken := issue("other-member")
	_, otherCookie, err := issueMemberDevice(ctx, db, other, browserDevice, "member browser", now)
	if err != nil {
		t.Fatal(err)
	}
	browserCheck("POST", workerPage+"/grant", otherCookie, h.accounts.origin, "subject=other-member", http.StatusForbidden)
	if got := browserCheck("GET", "/", otherCookie, "", "", http.StatusOK).Body.String(); !strings.Contains(got, `"Workers":[]`) {
		t.Fatal("member home did not reflect worker access")
	}
	check := func(method, path, secret, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://hub.example"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Cookie", "private=fixture")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, rec.Code, want)
		}
		return rec
	}
	base := "/api/account/nodes/" + node.ID + "/api/sessions"
	check("POST", base, otherToken, `{}`, http.StatusNotFound)
	check("POST", base, ownerToken, `{"model_id":"other"}`, http.StatusConflict)
	check("POST", base+"?irrelevant=secret", ownerToken, `{"project_path":"/outside"}`, http.StatusOK)
	browserCheck("POST", workerPage+"/grant", adminCookie, h.accounts.origin, "subject=other-member", http.StatusSeeOther)
	if got := browserCheck("GET", "/access/workers", adminCookie, "", "", http.StatusOK).Body.String(); !strings.Contains(got, "other-member") {
		t.Fatal("owner page did not list the grant")
	}
	if got := check("GET", base, otherToken, "", http.StatusOK).Body.String(); strings.Contains(got, sessionID) {
		t.Fatal("another member could list the session")
	}
	check("GET", base+"/"+sessionID, otherToken, "", http.StatusNotFound)
	check("POST", base+"/"+sessionID+"/cancel", otherToken, "", http.StatusNotFound)
	check("GET", base+"/"+sessionID+"/events", otherToken, "", http.StatusNotFound)
	check("GET", base+"/"+sessionID[:8], otherToken, "", http.StatusNotFound)
	check("GET", "/api/hub/proxy/"+node.ID+"/api/sessions", ownerToken, "", http.StatusUnauthorized)
	check("GET", base+"/"+sessionID+"/../../config", ownerToken, "", http.StatusTemporaryRedirect)
	check("GET", base+"/"+sessionID+"/config", ownerToken, "", http.StatusNotFound)
	if reached.Load() != 1 {
		t.Fatalf("denied requests reached the worker: %d", reached.Load())
	}
	events := check("GET", base+"/"+sessionID+"/events", ownerToken, "", http.StatusOK)
	if !strings.Contains(events.Body.String(), "data: fixture") || events.Header().Get("Set-Cookie") != "" {
		t.Fatal("invalid proxied event response")
	}
	check("GET", base+"/"+sessionID[:8], ownerToken, "", http.StatusOK)
	node.Workspace = "/other/project"
	check("POST", base+"/"+sessionID+"/submit", ownerToken, `{}`, http.StatusConflict)
	node.Workspace = "/projects/workspace"
	browserCheck("POST", workerPage+"/grants/"+owner+"/revoke", adminCookie, h.accounts.origin, "", http.StatusSeeOther)
	check("POST", base+"/"+sessionID+"/cancel", ownerToken, "", http.StatusNotFound)
	cli, err := authenticateHubDevice(ctx, db, otherToken, cliDevice, now)
	if err != nil {
		t.Fatal(err)
	}
	devicePage := "/access/devices/" + cli.id + "/revoke"
	browserCheck("POST", devicePage, adminCookie, h.accounts.origin, "", http.StatusNotFound)
	if got := browserCheck("GET", "/access/devices", otherCookie, "", "", http.StatusOK).Body.String(); !strings.Contains(got, devicePage) || strings.Contains(got, otherToken) {
		t.Fatal("browser did not list the member's device safely")
	}
	browserCheck("POST", devicePage, otherCookie, h.accounts.origin, "", http.StatusSeeOther)
	check("GET", "/api/account/nodes", otherToken, "", http.StatusUnauthorized)
	_, renewedOther := issue("other-member")
	// The owner cannot remove itself; the Hub says why.
	browserCheck("POST", "/access/members/"+admin+"/revoke", adminCookie, h.accounts.origin, "", http.StatusForbidden)
	browserCheck("POST", "/access/members/"+other+"/revoke", adminCookie, h.accounts.origin, "", http.StatusSeeOther)
	browserCheck("GET", "/", otherCookie, "", "", http.StatusSeeOther)
	check("GET", "/api/account/nodes", renewedOther, "", http.StatusUnauthorized)
	browserCheck("POST", workerPage+"/grant", adminCookie, h.accounts.origin, "subject=other-member", http.StatusConflict)
	browserCheck("POST", "/access/members/"+other+"/restore", adminCookie, h.accounts.origin, "", http.StatusSeeOther)
	check("GET", "/api/account/nodes", renewedOther, "", http.StatusUnauthorized)
	_, restoredOther := issue("other-member")
	check("GET", base+"/"+sessionID, restoredOther, "", http.StatusNotFound)
	browserCheck("POST", workerPage+"/grant", adminCookie, h.accounts.origin, "subject=other-member", http.StatusSeeOther)
	check("GET", base+"/"+sessionID, restoredOther, "", http.StatusNotFound)
	if reached.Load() != 3 {
		t.Fatalf("unexpected worker requests: %d", reached.Load())
	}
}

func TestAccountSessionOperation(t *testing.T) {
	tests := []struct {
		method, action string
		want           bool
	}{
		{http.MethodPost, "submit", true},
		{http.MethodPost, "suggest", true},
		{http.MethodPost, "permissions", true},
		{http.MethodGet, "permissions", false},
		{http.MethodGet, "suggest", false},
		{http.MethodPost, "config", false},
		{http.MethodGet, "events", true},
		{http.MethodDelete, "", true},
		{http.MethodDelete, "suggest", false},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.action, func(t *testing.T) {
			if got := accountSessionOperation(tt.method, tt.action); got != tt.want {
				t.Fatalf("accountSessionOperation(%q, %q) = %v, want %v", tt.method, tt.action, got, tt.want)
			}
		})
	}
}
