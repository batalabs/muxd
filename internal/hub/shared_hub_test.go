// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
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
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/zalando/go-keyring"
)

func TestSharedHubTwoMembersTwoWorkers(t *testing.T) {
	keyring.MockInit()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	identity := newIdentityFixture(t)
	priorTransport := http.DefaultTransport
	http.DefaultTransport = identity.server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = priorTransport })

	db := openIdentityTestDB(t)
	h := NewHub(db, nil, nil, "legacy-shared-fixture")
	hubStoreDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hub-store.db"))
	if err != nil {
		t.Fatal(err)
	}
	hubStore, err := store.NewFromDB(hubStoreDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hubStore.Close() })
	h.SetStore(hubStore)
	routes := http.NewServeMux()
	hubServer := httptest.NewUnstartedServer(routes)
	hubServer.StartTLS()
	defer hubServer.Close()
	origin := hubServer.URL // https://127.0.0.1:<port>, an IP covered by the fixture certificate
	oidcCtx := oidc.ClientContext(ctx, identity.server.Client())
	if err := h.EnableAccounts(oidcCtx, AccountConfig{Issuer: identity.server.URL, ClientID: "muxd", Origin: origin, OwnerSubject: "owner"}); err != nil {
		t.Fatal(err)
	}
	hostedFixture := &sharedProvider{started: make(chan string, 4), stopped: make(chan string, 4)}
	h.accounts.modelSecrets = keyringModelSecrets{}
	h.accounts.verifyModelKeys = false // fixture keys never reach a provider
	h.accounts.modelProvider = func(string) (provider.Provider, error) { return hostedFixture, nil }
	h.registerRoutes(routes)

	// browser signs a subject in through the identity fixture with a cookie jar.
	browser := func(subject string) *http.Client {
		t.Helper()
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Jar: jar, Transport: identity.server.Client().Transport, Timeout: 10 * time.Second}
		identity.subject.Store(subject)
		resp, err := client.Get(origin + "/login")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Request.URL.String() != origin+"/" {
			t.Fatalf("%s browser sign-in ended at HTTP %d", subject, resp.StatusCode)
		}
		return client
	}
	form := func(client *http.Client, path string, values url.Values, want int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, strings.NewReader(values.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		noFollow := *client
		noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := noFollow.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("POST %s got HTTP %d, want %d", path, resp.StatusCode, want)
		}
		if strings.Contains(string(raw), "shared-provider-key") {
			t.Fatalf("POST %s exposed the provider key", path)
		}
		return string(raw)
	}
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
		client := &http.Client{Transport: identity.server.Client().Transport, Timeout: 10 * time.Second,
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
	// terminal runs the device sign-in a terminal performs, approved in the browser.
	terminal := func(member *http.Client) string {
		t.Helper()
		var grant struct {
			DeviceCode string `json:"device_code"`
			UserCode   string `json:"user_code"`
			URI        string `json:"verification_uri"`
		}
		if err := json.Unmarshal([]byte(api("POST", "/auth/device/begin", "", `{"label":"QA terminal"}`, http.StatusCreated)), &grant); err != nil {
			t.Fatal(err)
		}
		if grant.URI != origin+"/auth/device" {
			t.Fatal("device approval address is not the configured Hub origin")
		}
		form(member, "/auth/device", url.Values{"code": {grant.UserCode}}, http.StatusOK)
		form(member, "/auth/device/approve", url.Values{"code": {grant.UserCode}}, http.StatusOK)
		if _, err := db.Exec("UPDATE hub_auth_cli_grants SET next_poll = 0"); err != nil {
			t.Fatal(err)
		}
		var result struct{ Credential string }
		if err := json.Unmarshal([]byte(api("POST", "/auth/device/poll", "", `{"device_code":"`+grant.DeviceCode+`"}`, http.StatusOK)), &result); err != nil {
			t.Fatal(err)
		}
		api("POST", "/auth/device/poll", "", `{"device_code":"`+grant.DeviceCode+`"}`, http.StatusUnauthorized)
		api("POST", "/auth/device/status", result.Credential, "", http.StatusNoContent)
		return result.Credential
	}

	owner := browser("owner")
	identity.subject.Store("stranger")
	if resp, err := (&http.Client{Transport: identity.server.Client().Transport, Jar: mustJar(t)}).Get(origin + "/login"); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("a non-member signed in with HTTP %d", resp.StatusCode)
		}
	}
	form(owner, "/access/models", url.Values{"label": {"Hosted"}, "provider": {"openai"}, "model": {"fixture-model"},
		"credential": {"shared-provider-key"}}, http.StatusSeeOther)
	models, err := h.hostedModels(ctx)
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
		page := form(owner, "/access/workers/invite", url.Values{"endpoint": {worker.backend.URL}}, http.StatusOK)
		code := codePattern.FindStringSubmatch(page)
		if len(code) != 2 {
			t.Fatal("owner did not receive a pairing code")
		}
		enroll := `{"code":"` + code[1] + `","name":"Shared box"}`
		var paired struct{ ID, Credential string }
		if err := json.Unmarshal([]byte(api("POST", "/auth/workers/enroll", "", enroll, http.StatusCreated)), &paired); err != nil {
			t.Fatal(err)
		}
		api("POST", "/auth/workers/enroll", "", enroll, http.StatusUnauthorized)
		worker.ID, worker.Credential = paired.ID, paired.Credential
		worker.start(t, h, origin, "local-"+marker, api)
		return worker
	}
	first := pair("workspace-one")
	second := pair("workspace-two")
	if first.ID == second.ID {
		t.Fatal("workers with the same display name share an identity")
	}
	for _, worker := range []*sharedWorker{first, second} {
		for _, subject := range []string{"alice", "bob"} {
			form(owner, "/access/workers/"+worker.ID+"/grant", url.Values{"subject": {subject}}, http.StatusSeeOther)
		}
	}
	aliceBrowser, bobBrowser := browser("alice"), browser("bob")
	alice, bob := terminal(aliceBrowser), terminal(bobBrowser)

	nodes, err := NewAccountHubClient(origin, alice).ListNodes()
	if err != nil || len(nodes) != 2 || nodes[0].Name != nodes[1].Name || nodes[0].ID == nodes[1].ID {
		t.Fatal("member did not see both same-named workers as distinct choices")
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
		for _, pairing := range []struct {
			intruder string
			victim   string
		}{{bob, "alice"}, {alice, "bob"}} {
			for _, s := range sessions[pairing.victim] {
				base := "/api/account/nodes/" + s.worker.ID + "/api/sessions"
				if strings.Contains(api("GET", base, pairing.intruder, "", http.StatusOK), s.id) {
					t.Fatal("session list exposed another member's session")
				}
				for _, probe := range []struct{ method, path, body string }{
					{"GET", "/" + s.id, ""},
					{"GET", "/" + s.id[:8], ""},
					{"GET", "/" + s.id + "/messages", ""},
					{"GET", "/" + s.id + "/events", ""},
					{"GET", "/" + s.id + "/status", ""},
					{"POST", "/" + s.id + "/submit", `{"text":"read fixture"}`},
					{"POST", "/" + s.id + "/cancel", ""},
					{"POST", "/" + s.id + "/title", `{"title":"taken"}`},
					{"POST", "/" + s.id + "/branch", `{"at_sequence":0}`},
					{"DELETE", "/" + s.id, ""},
				} {
					api(probe.method, base+probe.path, pairing.intruder, probe.body, http.StatusNotFound)
				}
				api("GET", "/api/hub/proxy/"+s.worker.ID+"/api/sessions/"+s.id, pairing.intruder, "", http.StatusUnauthorized)
				api("GET", "/api/hub/sessions", pairing.intruder, "", http.StatusUnauthorized)
				if _, err := s.client.GetSession(s.id); err != nil {
					t.Fatal("the owning member lost access after another member's probes")
				}
			}
		}
		page := func(client *http.Client, worker string) string {
			t.Helper()
			resp, err := client.Get(origin + "/access/sessions?worker=" + url.QueryEscape(worker))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			return string(raw)
		}
		for _, s := range sessions["alice"] {
			if got := page(bobBrowser, s.worker.ID); strings.Contains(got, s.id) {
				t.Fatal("browser session page exposed another member's session")
			} else if !strings.Contains(page(aliceBrowser, s.worker.ID), s.id) {
				t.Fatal("browser session page omitted the member's own session")
			}
		}
	})

	t.Run("hosted cancellation through both workers", func(t *testing.T) {
		for _, s := range []placed{sessions["alice"][0], sessions["bob"][1]} {
			done := make(chan error, 1)
			prompt := "cancel " + s.id
			go func() { done <- s.client.Submit(s.id, prompt, nil, "", func(daemon.SSEEvent) {}) }()
			select {
			case got := <-hostedFixture.started:
				if got != prompt {
					t.Fatal("a different session reached the provider")
				}
			case <-ctx.Done():
				t.Fatal("hosted turn did not start")
			}
			intruder := bob
			if s.client.AuthToken() == bob {
				intruder = alice
			}
			api("POST", "/api/account/nodes/"+s.worker.ID+"/api/sessions/"+s.id+"/cancel", intruder, "", http.StatusNotFound)
			if err := s.client.Cancel(s.id); err != nil {
				t.Fatal(err)
			}
			select {
			case <-hostedFixture.stopped:
			case <-ctx.Done():
				t.Fatal("cancel never reached the Hub provider")
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("cancelled stream never closed")
			}
		}
	})

	t.Run("incompatible model and offline worker fail fast", func(t *testing.T) {
		api("POST", "/api/worker/"+second.ID+"/heartbeat", second.Credential, `{"engines":["native"]}`, http.StatusOK)
		started := time.Now()
		body := api("POST", "/api/account/nodes/"+second.ID+"/api/sessions", alice, `{"model_id":"`+modelID+`"}`, http.StatusConflict)
		if !strings.Contains(body, "compatible") {
			t.Fatal("incompatible model error is unclear")
		}
		api("POST", "/api/worker/"+second.ID+"/heartbeat", second.Credential, `{"engines":["hub-inference"]}`, http.StatusOK)
		api("POST", "/api/worker/"+second.ID+"/offline", second.Credential, "", http.StatusNoContent)
		body = api("POST", "/api/account/nodes/"+second.ID+"/api/sessions", alice, `{"model_id":"`+modelID+`"}`, http.StatusServiceUnavailable)
		if !strings.Contains(body, "offline") {
			t.Fatal("offline worker error is unclear")
		}
		api("POST", "/api/account/nodes/"+second.ID+"/api/sessions/"+sessions["alice"][1].id+"/submit", alice, `{"text":"x"}`, http.StatusServiceUnavailable)
		if time.Since(started) > 5*time.Second {
			t.Fatal("offline or incompatible requests were slow")
		}
		api("POST", "/api/worker/"+second.ID+"/heartbeat", second.Credential, "{}", http.StatusOK)
	})

	t.Run("worker restart keeps identity and sessions", func(t *testing.T) {
		first.start(t, h, origin, "restarted-local-token", api)
		if node := h.getNode(first.ID); node == nil || node.Status != StatusOnline || node.Name != "Shared box" {
			t.Fatal("restarted worker did not reconnect under its identity")
		}
		s := sessions["alice"][0]
		if got, err := s.client.GetSession(s.id); err != nil || got.ProjectPath != first.Workspace {
			t.Fatal("member could not resume a session after the worker restarted")
		}
	})

	t.Run("worker revocation cuts access", func(t *testing.T) {
		form(owner, "/access/workers/"+first.ID+"/revoke", nil, http.StatusSeeOther)
		if strings.Contains(api("GET", "/api/account/nodes", alice, "", http.StatusOK), first.ID) {
			t.Fatal("revoked worker is still offered")
		}
		api("GET", "/api/account/nodes/"+first.ID+"/api/sessions/"+sessions["alice"][0].id, alice, "", http.StatusNotFound)
		api("POST", "/api/worker/"+first.ID+"/heartbeat", first.Credential, "{}", http.StatusUnauthorized)
		api("POST", "/api/worker/register", first.Credential, `{"token":"again"}`, http.StatusUnauthorized)
		if _, err := sessions["bob"][1].client.GetSession(sessions["bob"][1].id); err != nil {
			t.Fatal("revoking one worker affected another")
		}
	})
}
