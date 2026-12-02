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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
)

// TestPasswordHubTwoMembersTwoWorkers runs the shared Hub end to end in
// password mode: owner setup, invited members, worker grants by username,
// terminal approval, and member isolation across two workers.
func TestPasswordHubTwoMembersTwoWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	f := newPasswordHub(t)
	// Clients built inside muxd use the default transport; trust the test certificate.
	priorTransport := http.DefaultTransport
	http.DefaultTransport = f.server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = priorTransport })
	hostedFixture := &sharedProvider{started: make(chan string, 4), stopped: make(chan string, 4)}
	f.h.accounts.modelSecrets = keyringModelSecrets{}
	f.h.accounts.modelProvider = func(string) (provider.Provider, error) { return hostedFixture, nil }
	origin := f.origin

	api := func(method, path, bearer, body string, want int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		client := &http.Client{Transport: f.server.Client().Transport, Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s got HTTP %d, want %d: %s", method, path, resp.StatusCode, want, strings.TrimSpace(string(raw)))
		}
		return string(raw)
	}
	form := func(client *http.Client, path string, values url.Values, want int) string {
		t.Helper()
		got := f.post(client, path, values)
		if got.status != want {
			t.Fatalf("POST %s got HTTP %d, want %d", path, got.status, want)
		}
		if strings.Contains(got.body, "shared-provider-key") {
			t.Fatalf("POST %s exposed the provider key", path)
		}
		return got.body
	}
	terminal := func(member *http.Client) string {
		t.Helper()
		var grant struct {
			DeviceCode string `json:"device_code"`
			UserCode   string `json:"user_code"`
		}
		if err := json.Unmarshal([]byte(api("POST", "/auth/device/begin", "", `{"label":"QA terminal"}`, http.StatusCreated)), &grant); err != nil {
			t.Fatal(err)
		}
		if body := form(member, "/auth/device", url.Values{"code": {"WRONG2-CODE22"}}, http.StatusBadRequest); !strings.Contains(body, `name="code"`) || !strings.Contains(body, "mistyped") {
			t.Fatalf("a mistyped code did not show the code form again: %.300s", body)
		}
		form(member, "/auth/device", url.Values{"code": {grant.UserCode}}, http.StatusOK)
		form(member, "/auth/device/approve", url.Values{"code": {grant.UserCode}}, http.StatusOK)
		if _, err := f.db.Exec("UPDATE hub_auth_cli_grants SET next_poll = 0"); err != nil {
			t.Fatal(err)
		}
		var result struct{ Credential string }
		if err := json.Unmarshal([]byte(api("POST", "/auth/device/poll", "", `{"device_code":"`+grant.DeviceCode+`"}`, http.StatusOK)), &result); err != nil {
			t.Fatal(err)
		}
		api("POST", "/auth/device/status", result.Credential, "", http.StatusNoContent)
		return result.Credential
	}

	owner := f.setupOwner()
	form(owner, "/access/models", url.Values{"label": {"Hosted"}, "provider": {"openai"}, "model": {"fixture-model"},
		"credential": {"shared-provider-key"}}, http.StatusSeeOther)
	models, err := f.h.hostedModels(ctx)
	if err != nil || len(models) != 1 {
		t.Fatalf("hosted model count %d", len(models))
	}
	modelID := models[0].ID

	codePattern := regexp.MustCompile(`<strong>([a-zA-Z0-9_-]{43})</strong>`)
	pair := func(marker string) *sharedWorker {
		t.Helper()
		worker := &sharedWorker{Workspace: t.TempDir()}
		if err := os.WriteFile(filepath.Join(worker.Workspace, "identity.txt"), []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		sqlDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "sessions.db"))
		if err != nil {
			t.Fatal(err)
		}
		worker.store, err = store.NewFromDB(sqlDB)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = worker.store.Close() })
		worker.backend = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			worker.handler.Load().(http.Handler).ServeHTTP(w, r)
		}))
		t.Cleanup(worker.backend.Close)
		code := codePattern.FindStringSubmatch(form(owner, "/access/workers/invite", url.Values{"endpoint": {worker.backend.URL}}, http.StatusOK))
		if len(code) != 2 {
			t.Fatal("owner did not receive a pairing code")
		}
		var paired struct{ ID, Credential string }
		enroll := `{"code":"` + code[1] + `","name":"Shared box"}`
		if err := json.Unmarshal([]byte(api("POST", "/auth/workers/enroll", "", enroll, http.StatusCreated)), &paired); err != nil {
			t.Fatal(err)
		}
		worker.ID, worker.Credential = paired.ID, paired.Credential
		worker.start(t, f.h, origin, "local-"+marker, api)
		return worker
	}
	first, second := pair("workspace-one"), pair("workspace-two")

	aliceBrowser := f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	bobBrowser := f.join(f.createLink(owner, "/access/members/invite"), "bob", "bob password 12")
	alice, bob := terminal(aliceBrowser), terminal(bobBrowser)
	if nodes := api("GET", "/api/account/nodes", alice, "", http.StatusOK); strings.Contains(nodes, first.ID) {
		t.Fatal("a member saw a worker before it was granted")
	}
	for _, worker := range []*sharedWorker{first, second} {
		for _, name := range []string{"alice", "bob"} {
			form(owner, "/access/workers/"+worker.ID+"/grant", url.Values{"subject": {name}}, http.StatusSeeOther)
		}
	}
	nodes, err := NewAccountHubClient(origin, alice).ListNodes()
	if err != nil || len(nodes) != 2 || nodes[0].ID == nodes[1].ID {
		t.Fatal("member did not see both granted workers")
	}

	type placed struct {
		client *daemon.DaemonClient
		id     string
		worker *sharedWorker
	}
	open := func(credential string, worker *sharedWorker) placed {
		t.Helper()
		d := daemon.NewDaemonClient(0)
		d.SetBaseURL(origin + "/api/account/nodes/" + worker.ID)
		d.SetAuthToken(credential)
		d.RestrictRedirects()
		id, err := d.CreateSession("ignored-client-path", modelID)
		if err != nil {
			t.Fatal(err)
		}
		return placed{d, id, worker}
	}
	sessions := map[string][]placed{
		"alice": {open(alice, first), open(alice, second)},
		"bob":   {open(bob, first), open(bob, second)},
	}
	for name, owned := range sessions {
		for _, s := range owned {
			var reply strings.Builder
			if err := s.client.Submit(s.id, "read fixture", nil, "", func(event daemon.SSEEvent) { reply.WriteString(event.DeltaText) }); err != nil {
				t.Fatalf("%s submit: %v", name, err)
			}
			want := map[*sharedWorker]string{first: "workspace-one", second: "workspace-two"}[s.worker]
			if !strings.Contains(reply.String(), want) {
				t.Fatalf("%s did not stream the result from its worker workspace", name)
			}
		}
	}

	t.Run("members cannot reach each other's sessions", func(t *testing.T) {
		for _, pairing := range []struct{ intruder, victim string }{{bob, "alice"}, {alice, "bob"}} {
			for _, s := range sessions[pairing.victim] {
				base := "/api/account/nodes/" + s.worker.ID + "/api/sessions"
				if strings.Contains(api("GET", base, pairing.intruder, "", http.StatusOK), s.id) {
					t.Fatal("session list exposed another member's session")
				}
				for _, probe := range []struct{ method, path, body string }{
					{"GET", "/" + s.id, ""},
					{"GET", "/" + s.id + "/messages", ""},
					{"POST", "/" + s.id + "/submit", `{"text":"read fixture"}`},
					{"DELETE", "/" + s.id, ""},
				} {
					api(probe.method, base+probe.path, pairing.intruder, probe.body, http.StatusNotFound)
				}
				api("GET", "/api/hub/sessions", pairing.intruder, "", http.StatusUnauthorized)
				if _, err := s.client.GetSession(s.id); err != nil {
					t.Fatal("the owning member lost access after another member's probes")
				}
			}
		}
		if got := f.get(bobBrowser, "/access/workers"); got.status != http.StatusForbidden {
			t.Fatalf("a member opened worker access: HTTP %d", got.status)
		}
	})

	t.Run("password reset cuts the member's terminal", func(t *testing.T) {
		link := f.createLink(owner, "/access/members/"+f.memberID("bob")+"/reset")
		form(f.browser(), link, url.Values{"password": {"bob password 99"}, "confirm": {"bob password 99"}}, http.StatusOK)
		api("GET", "/api/account/nodes", bob, "", http.StatusUnauthorized)
		if _, err := sessions["alice"][0].client.GetSession(sessions["alice"][0].id); err != nil {
			t.Fatal("resetting bob affected alice")
		}
	})
}
