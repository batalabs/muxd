// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/store"
)

const ownerPassword = "owner password 1"

// passwordHub is a shared Hub in password mode behind a TLS test server.
type passwordHub struct {
	t         *testing.T
	h         *Hub
	db        *sql.DB
	origin    string
	server    *httptest.Server
	setupCode string
}

func newPasswordHub(t *testing.T) *passwordHub {
	t.Helper()
	db := openIdentityTestDB(t)
	h := NewHub(db, nil, nil, "legacy-password-fixture")
	storeDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hub-store.db"))
	if err != nil {
		t.Fatal(err)
	}
	hubStore, err := store.NewFromDB(storeDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hubStore.Close() })
	h.SetStore(hubStore)
	routes := http.NewServeMux()
	server := httptest.NewUnstartedServer(routes)
	server.StartTLS()
	t.Cleanup(server.Close)
	start, err := h.EnablePasswordAccounts(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if start.SetupCode == "" {
		t.Fatal("a Hub without an owner did not create a setup code")
	}
	h.accounts.password.params = fastArgon2Params
	h.accounts.verifyModelKeys = false // fixture keys never reach a provider
	h.accounts.password.limiter.delay = func(context.Context, time.Duration) {}
	h.registerRoutes(routes)
	return &passwordHub{t: t, h: h, db: db, origin: server.URL, server: server, setupCode: start.SetupCode}
}

// browser returns a client with a cookie jar that does not follow redirects.
func (f *passwordHub) browser() *http.Client {
	f.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return &http.Client{Jar: jar, Transport: f.server.Client().Transport, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type pageResult struct {
	status   int
	location string
	body     string
}

func (f *passwordHub) do(client *http.Client, method, path string, form url.Values, origin string) pageResult {
	f.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, f.origin+path, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return pageResult{status: resp.StatusCode, location: resp.Header.Get("Location"), body: string(raw)}
}

func (f *passwordHub) get(client *http.Client, path string) pageResult {
	f.t.Helper()
	return f.do(client, http.MethodGet, path, nil, "")
}

func (f *passwordHub) post(client *http.Client, path string, form url.Values) pageResult {
	f.t.Helper()
	return f.do(client, http.MethodPost, path, form, f.origin)
}

// setupOwner creates the owner "owner" and returns its signed-in browser.
func (f *passwordHub) setupOwner() *http.Client {
	f.t.Helper()
	owner := f.browser()
	got := f.post(owner, "/setup", url.Values{"code": {f.setupCode}, "username": {"Owner"},
		"password": {ownerPassword}, "confirm": {ownerPassword}})
	if got.status != http.StatusSeeOther || got.location != "/" {
		f.t.Fatalf("setup = HTTP %d to %q: %s", got.status, got.location, got.body)
	}
	return owner
}

// login signs username in and fails the test unless it succeeds.
func (f *passwordHub) login(username, password string) *http.Client {
	f.t.Helper()
	client := f.browser()
	got := f.post(client, "/login", url.Values{"username": {username}, "password": {password}})
	if got.status != http.StatusSeeOther || got.location != "/" {
		f.t.Fatalf("login %s = HTTP %d to %q: %s", username, got.status, got.location, got.body)
	}
	return client
}

var linkPattern = regexp.MustCompile(`<strong>https://[^/]+(/(?:join|reset)/[A-Za-z0-9_-]{43})</strong>`)

// createLink posts an owner action and returns the path of the link shown once.
func (f *passwordHub) createLink(owner *http.Client, path string) string {
	f.t.Helper()
	got := f.post(owner, path, url.Values{})
	match := linkPattern.FindStringSubmatch(got.body)
	if got.status != http.StatusOK || len(match) != 2 {
		f.t.Fatalf("POST %s = HTTP %d without a link", path, got.status)
	}
	return match[1]
}

// join uses an invite link to create a member and returns its browser.
func (f *passwordHub) join(link, username, password string) *http.Client {
	f.t.Helper()
	client := f.browser()
	got := f.post(client, link, url.Values{"username": {username}, "password": {password}, "confirm": {password}})
	if got.status != http.StatusSeeOther || got.location != "/" {
		f.t.Fatalf("join %s = HTTP %d to %q: %s", username, got.status, got.location, got.body)
	}
	return client
}

func (f *passwordHub) memberID(username string) string {
	f.t.Helper()
	var id string
	if err := f.db.QueryRow("SELECT id FROM hub_auth_members WHERE issuer=? AND subject=?", passwordIssuer, username).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *passwordHub) activeDevices(username string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow("SELECT count(*) FROM hub_auth_devices WHERE member_id=? AND revoked_at IS NULL",
		f.memberID(username)).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}
