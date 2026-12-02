// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestAccountWorkerEnrollmentAndScope(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	h := NewHub(db, nil, nil, "legacy-fixture")
	h.accounts = &hubAccounts{origin: "https://hub.example", host: "hub.example"}
	routes := http.NewServeMux()
	h.registerRoutes(routes)
	owner, err := admitHubMember(ctx, db, "https://issuer.example", "operator", "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, ownerSession, err := issueMemberDevice(ctx, db, owner, browserDevice, "browser", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, bearer, cookie, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://hub.example"+path, strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: accountCookie, Value: cookie})
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		result := httptest.NewRecorder()
		routes.ServeHTTP(result, req)
		return result
	}
	requireStatus := func(res *httptest.ResponseRecorder, want int) {
		t.Helper()
		if res.Code != want {
			t.Fatalf("status %d, want %d", res.Code, want)
		}
	}
	// Only owners with a same-origin request can generate codes for reachable
	// TLS endpoints. Worker-supplied address information cannot replace it.
	form := url.Values{"endpoint": {"https://approved-worker.example:8443"}}.Encode()
	requireStatus(request("POST", "/access/workers/invite", form, "", ownerSession, "https://other.example"), http.StatusForbidden)
	requireStatus(request("POST", "/access/workers/invite", url.Values{"endpoint": {"http://worker.example"}}.Encode(), "", ownerSession, "https://hub.example"), http.StatusBadRequest)
	invite := request("POST", "/access/workers/invite", form, "", ownerSession, "https://hub.example")
	requireStatus(invite, http.StatusOK)
	code := regexp.MustCompile(`<strong>([a-zA-Z0-9_-]{43})</strong>`).FindStringSubmatch(invite.Body.String())
	if len(code) != 2 {
		t.Fatal("owner did not receive a pairing code")
	}
	reqBody, err := json.Marshal(map[string]string{"code": code[1], "name": "Build machine"})
	if err != nil {
		t.Fatal(err)
	}
	join := request("POST", "/auth/workers/enroll", string(reqBody), "", "", "")
	requireStatus(join, http.StatusCreated)
	var paired struct{ ID, Credential string }
	if err := json.Unmarshal(join.Body.Bytes(), &paired); err != nil {
		t.Fatal(err)
	}
	if paired.ID == "" || paired.Credential == "" {
		t.Fatal("missing pairing result")
	}
	requireStatus(request("POST", "/auth/workers/enroll", string(reqBody), "", "", ""), http.StatusUnauthorized)
	registration := `{"host":"unapproved.example","port":1234,"instance_id":"other","name":"Unapproved","token":"fixture-node-credential","engines":["native"]}`
	requireStatus(request("POST", "/api/worker/register", registration, paired.Credential, "", ""), http.StatusCreated)
	requireStatus(request("POST", "/api/worker/register", registration, paired.Credential, "", ""), http.StatusCreated)
	node := h.getNode(paired.ID)
	if node == nil || node.origin() != "https://approved-worker.example:8443" || node.InstanceID != paired.ID || node.Name != "Build machine" {
		t.Fatal("registration did not preserve the approved worker identity and endpoint")
	}
	requireStatus(request("GET", "/api/hub/settings", "", paired.Credential, "", ""), http.StatusUnauthorized)
	requireStatus(request("POST", "/api/worker/other/heartbeat", "{}", paired.Credential, "", ""), http.StatusForbidden)
	requireStatus(request("POST", "/api/worker/"+paired.ID+"/heartbeat", "{}", paired.Credential, "", ""), http.StatusOK)
	requireStatus(request("POST", "/api/worker/"+paired.ID+"/logs", `{"node_id":"other","message":"test"}`, paired.Credential, "", ""), http.StatusForbidden)
	requireStatus(request("POST", "/api/worker/"+paired.ID+"/logs", `{"message":"test"}`, paired.Credential, "", ""), http.StatusCreated)
	requireStatus(request("POST", "/api/worker/"+paired.ID+"/offline", "", paired.Credential, "", ""), http.StatusNoContent)
	restarted := NewHub(db, nil, nil, "legacy-fixture")
	if node := restarted.getNode(paired.ID); node == nil || node.origin() != "https://approved-worker.example:8443" || node.Status != StatusOffline {
		t.Fatal("worker identity or endpoint did not survive Hub restart")
	}
	requireStatus(request("POST", "/access/workers/"+paired.ID+"/revoke", "", "", ownerSession, "https://hub.example"), http.StatusSeeOther)
	if h.getNode(paired.ID) != nil {
		t.Fatal("revoked worker remains in routing table")
	}
	requireStatus(request("POST", "/api/worker/register", registration, paired.Credential, "", ""), http.StatusUnauthorized)
	requireStatus(request("POST", "/api/worker/"+paired.ID+"/heartbeat", "{}", paired.Credential, "", ""), http.StatusUnauthorized)
}

func TestEnrolledWorkerProxyUsesApprovedHTTPSOrigin(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions" || r.Header.Get("Authorization") != "Bearer worker-daemon-fixture" {
			http.Error(w, "unexpected worker request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	oldTransport := http.DefaultTransport
	http.DefaultTransport = backend.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	h := NewHub(openIdentityTestDB(t), nil, nil, "hub-fixture")
	h.nodes["paired"] = &Node{ID: "paired", Host: "unapproved.invalid", Port: 1, Endpoint: backend.URL,
		Status: StatusOnline, Token: "worker-daemon-fixture"}
	req := httptest.NewRequest(http.MethodGet, "https://hub.example/api/hub/proxy/paired/api/sessions", nil)
	req.SetPathValue("nodeID", "paired")
	req.SetPathValue("path", "api/sessions")
	req.Header.Set("Authorization", "Bearer hub-fixture")
	rec := httptest.NewRecorder()
	h.handleProxy(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("worker HTTPS proxy returned HTTP %d", rec.Code)
	}
}
