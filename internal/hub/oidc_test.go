// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

func TestHubOIDCVerifiesAuthCodeNonceAndAudience(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", "fixture-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	var issuerURL atomic.Value
	var expectedChallenge atomic.Value
	var expectedNonce atomic.Value
	var expectedOrigin atomic.Value
	expectedOrigin.Store("https://hub.example")
	web := http.NewServeMux()
	web.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		issuer := issuerURL.Load().(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token",
			"jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	web.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "fixture-signing-key", Use: "sig", Algorithm: "RS256"},
		}})
	})
	web.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		fields := r.URL.Query()
		callback := expectedOrigin.Load().(string) + oidcCallbackPath
		if fields.Get("redirect_uri") != callback || fields.Get("code_challenge") == "" || fields.Get("nonce") == "" {
			http.Error(w, "invalid browser authorization", http.StatusBadRequest)
			return
		}
		expectedChallenge.Store(fields.Get("code_challenge"))
		expectedNonce.Store(fields.Get("nonce"))
		redirect := url.Values{"code": {"browser-fixture"}, "state": {fields.Get("state")}}
		http.Redirect(w, r, callback+"?"+redirect.Encode(), http.StatusSeeOther)
	})
	web.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if err := r.ParseForm(); err != nil || r.Form.Get("redirect_uri") != expectedOrigin.Load().(string)+oidcCallbackPath ||
			oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier")) != expectedChallenge.Load().(string) {
			http.Error(w, "bad authorization proof", http.StatusBadRequest)
			return
		}
		code := r.Form.Get("code")
		if code == "redirect" {
			http.Redirect(w, r, "/redirect-target", http.StatusTemporaryRedirect)
			return
		}
		var audience any = "muxd"
		nonce := expectedNonce.Load().(string)
		issuer := issuerURL.Load().(string)
		expiry := time.Now().Add(time.Hour)
		switch code {
		case "bad-nonce":
			nonce = "unexpected"
		case "bad-audience":
			audience = "another-app"
		case "many-audiences":
			audience = []string{"muxd", "another-app"}
		case "bad-issuer":
			issuer = "https://other-issuer.example"
		case "expired":
			expiry = time.Now().Add(-time.Hour)
		}
		payload, _ := json.Marshal(map[string]any{
			"iss": issuer, "sub": "member-subject", "aud": audience, "nonce": nonce,
			"iat": time.Now().Unix(), "exp": expiry.Unix(),
		})
		signed, signErr := signer.Sign(payload)
		if signErr != nil {
			http.Error(w, "signing failed", http.StatusInternalServerError)
			return
		}
		compact, compactErr := signed.CompactSerialize()
		if compactErr != nil {
			http.Error(w, "serialization failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "fixture-access", "token_type": "Bearer", "id_token": compact})
	})
	web.HandleFunc("/redirect-target", func(w http.ResponseWriter, r *http.Request) {
		t.Error("OIDC code exchange followed a redirect")
		http.Error(w, "unexpected redirect", http.StatusBadRequest)
	})
	provider := httptest.NewTLSServer(web)
	defer provider.Close()
	issuer := provider.URL
	issuerURL.Store(issuer)
	ctx := oidc.ClientContext(context.Background(), provider.Client())
	client, err := initHubOIDC(ctx, oidcSettings{issuer: issuer, clientID: "muxd", origin: "https://hub.example"})
	if err != nil {
		t.Fatal(err)
	}
	request, target, err := client.begin()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	fields := parsed.Query()
	challenge := fields.Get("code_challenge")
	expectedChallenge.Store(challenge)
	expectedNonce.Store(request.nonce)
	if fields.Get("code_challenge_method") != "S256" || challenge == "" ||
		fields.Get("scope") != "openid" || fields.Get("state") != request.state || fields.Get("nonce") != request.nonce {
		t.Fatal("authorization request did not bind state, nonce and PKCE")
	}
	if _, err := client.finish(ctx, request, "wrong-state", request.nonce); !errors.Is(err, errHubCredential) || requests.Load() != 0 {
		t.Fatalf("invalid state reached token endpoint: %v", err)
	}
	identity, err := client.finish(ctx, request, request.state, request.nonce)
	if err != nil || identity.issuer != issuer || identity.subject != "member-subject" {
		t.Fatalf("verified identity: %+v, %v", identity, err)
	}
	for _, code := range []string{"bad-nonce", "bad-audience", "many-audiences", "bad-issuer", "expired", "redirect"} {
		if _, err := client.finish(ctx, request, request.state, code); err == nil {
			t.Fatalf("accepted %s token response", code)
		}
	}

	t.Run("owner signs into protected Hub routes", func(t *testing.T) {
		db := openIdentityTestDB(t)
		h := NewHub(db, nil, nil, "legacy-fixture")
		settings := AccountConfig{Issuer: issuer, ClientID: "muxd", Origin: "https://hub.example",
			OwnerSubject: "member-subject"}
		if err := h.EnableAccounts(ctx, settings); err != nil {
			t.Fatal(err)
		}
		routes := http.NewServeMux()
		h.registerRoutes(routes)
		do := func(method, path string, cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
			t.Helper()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(method, "https://hub.example"+path, nil)
			if cookie != nil {
				req.AddCookie(cookie)
			}
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			routes.ServeHTTP(rec, req)
			return rec
		}
		mustStatus := func(rec *httptest.ResponseRecorder, status int) {
			t.Helper()
			if rec.Code != status {
				t.Fatalf("status %d, want %d", rec.Code, status)
			}
		}
		mustStatus(do("POST", "/login", nil, nil), http.StatusUnauthorized)
		mustStatus(do("GET", "/settings", &http.Cookie{Name: "hub_token", Value: "legacy-fixture"}, nil), http.StatusSeeOther)
		mustStatus(do("GET", "/api/hub/settings", nil, map[string]string{
			"Authorization": "Bearer legacy-fixture",
		}), http.StatusUnauthorized)
		mustStatus(do("GET", "/api/hub/settings?token=legacy-fixture", nil, nil), http.StatusUnauthorized)
		mustStatus(do("POST", "/api/hub/nodes/register", nil, map[string]string{
			"Authorization": "Bearer legacy-fixture",
		}), http.StatusUnauthorized)
		// Unauthenticated sign-in starts keep no server state, so a flood of
		// them cannot block a real sign-in.
		for range 4 * 128 {
			mustStatus(do("GET", "/login", nil, nil), http.StatusSeeOther)
		}
		login := do("GET", "/login", nil, nil)
		mustStatus(login, http.StatusSeeOther)
		pending := login.Result().Cookies()[0]
		if pending.Name != pendingCookie || !pending.Secure || !pending.HttpOnly {
			t.Fatal("unsafe OIDC request cookie")
		}
		target, err := url.Parse(login.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		expectedNonce.Store(target.Query().Get("nonce"))
		expectedChallenge.Store(target.Query().Get("code_challenge"))
		callback := oidcCallbackPath + "?state=" + url.QueryEscape(target.Query().Get("state")) + "&code=valid"
		mustStatus(do("GET", callback, nil, nil), http.StatusUnauthorized)
		approval := do("GET", callback, pending, nil)
		mustStatus(approval, http.StatusSeeOther)
		var session *http.Cookie
		for _, cookie := range approval.Result().Cookies() {
			if cookie.Name == accountCookie {
				session = cookie
			}
		}
		if session == nil || !session.Secure || !session.HttpOnly || session.Value == "" {
			t.Fatal("unsafe account session cookie")
		}
		mustStatus(do("GET", callback, pending, nil), http.StatusUnauthorized)
		mustStatus(do("GET", "/settings", session, nil), http.StatusOK)
		t.Run("approve and revoke terminal", func(t *testing.T) {
			req := func(path, body string, cookie *http.Cookie, contentType, origin, bearer string) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(http.MethodPost, "https://hub.example"+path, strings.NewReader(body))
				r.Header.Set("Content-Type", contentType)
				if cookie != nil {
					r.AddCookie(cookie)
				}
				if origin != "" {
					r.Header.Set("Origin", origin)
				}
				if bearer != "" {
					r.Header.Set("Authorization", "Bearer "+bearer)
				}
				rec := httptest.NewRecorder()
				routes.ServeHTTP(rec, r)
				return rec
			}
			mustStatus(do("GET", "/auth/device", nil, nil), http.StatusSeeOther)
			begin := req("/auth/device/begin", `{"label":"QA terminal"}`, nil, "application/json", "", "")
			mustStatus(begin, http.StatusCreated)
			var grant map[string]json.RawMessage
			if err := json.Unmarshal(begin.Body.Bytes(), &grant); err != nil {
				t.Fatal(err)
			}
			poll := func() *httptest.ResponseRecorder {
				return req("/auth/device/poll", `{"device_code":`+string(grant["device_code"])+`}`, nil, "application/json", "", "")
			}
			advancePoll := func() {
				t.Helper()
				if _, err := db.Exec("UPDATE hub_auth_cli_grants SET next_poll = 0"); err != nil {
					t.Fatal(err)
				}
			}
			mustStatus(poll(), http.StatusTooManyRequests)
			advancePoll()
			mustStatus(poll(), http.StatusAccepted)
			var code string
			if err := json.Unmarshal(grant["user_code"], &code); err != nil {
				t.Fatal(err)
			}
			form := url.Values{"code": {code}}.Encode()
			review := req("/auth/device", form, session, "application/x-www-form-urlencoded", "https://hub.example", "")
			mustStatus(review, http.StatusOK)
			if !strings.Contains(review.Body.String(), "QA terminal") || !strings.Contains(review.Body.String(), "member-subject") {
				t.Fatal("approval omitted the device or member identity")
			}
			approve := func(origin string) *httptest.ResponseRecorder {
				return req("/auth/device/approve", form, session, "application/x-www-form-urlencoded", origin, "")
			}
			mustStatus(approve("https://unexpected.example"), http.StatusForbidden)
			mustStatus(approve("https://hub.example"), http.StatusOK)
			advancePoll()
			result := poll()
			mustStatus(result, http.StatusOK)
			var response struct{ Credential string }
			if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if _, err := authenticateHubDevice(ctx, db, response.Credential, cliDevice, time.Now()); err != nil {
				t.Fatal(err)
			}
			mustStatus(req("/auth/device/status", "", nil, "application/json", "", response.Credential), http.StatusNoContent)
			mustStatus(poll(), http.StatusUnauthorized)
			mustStatus(req("/auth/device/logout", "", nil, "application/json", "", session.Value), http.StatusUnauthorized)
			mustStatus(req("/auth/device/logout", "", nil, "application/json", "", response.Credential), http.StatusNoContent)
			mustStatus(req("/auth/device/status", "", nil, "application/json", "", response.Credential), http.StatusUnauthorized)
			if _, err := authenticateHubDevice(ctx, db, response.Credential, cliDevice, time.Now()); !errors.Is(err, errHubCredential) {
				t.Fatalf("CLI logout did not revoke device: %v", err)
			}
		})
		mustStatus(do("POST", "/logout", session, map[string]string{"Origin": "https://other.example"}), http.StatusForbidden)
		mustStatus(do("GET", "/settings", session, nil), http.StatusOK)
		mustStatus(do("POST", "/logout", session, map[string]string{"Origin": "https://hub.example"}), http.StatusOK)
		mustStatus(do("GET", "/settings", session, nil), http.StatusSeeOther)

		id, err := admitHubMember(ctx, db, issuer, "non-owner", "member")
		if err != nil {
			t.Fatal(err)
		}
		_, member, err := issueMemberDevice(ctx, db, id, browserDevice, "Browser", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		mustStatus(do("GET", "/settings", &http.Cookie{Name: accountCookie, Value: member}, nil), http.StatusForbidden)

		owner, err := findHubMember(ctx, db, issuer, "member-subject")
		if err != nil {
			t.Fatal(err)
		}
		if err := removeHubMember(ctx, db, owner, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := h.EnableAccounts(ctx, settings); err != nil {
			t.Fatal(err)
		}
		if _, err := findHubMember(ctx, db, issuer, "member-subject"); !errors.Is(err, errHubCredential) {
			t.Fatalf("startup restored a removed owner: %v", err)
		}
	})
	if chrome := os.Getenv("MUXD_QA_CHROME"); chrome != "" {
		t.Run("Chromium verifies signed browser identity and terminal approval", func(t *testing.T) {
			db := openIdentityTestDB(t)
			hub := NewHub(db, nil, nil, "legacy-fixture")
			routes := http.NewServeMux()
			server := httptest.NewTLSServer(routes)
			defer server.Close()
			expectedOrigin.Store(server.URL)
			if err := hub.EnableAccounts(ctx, AccountConfig{Issuer: issuer, ClientID: "muxd", Origin: server.URL, OwnerSubject: "member-subject"}); err != nil {
				t.Fatal(err)
			}
			hub.registerRoutes(routes)
			grant, err := beginCLIGrant(ctx, db, "Browser fixture terminal", "203.0.113.1", time.Now().Add(-cliPollInterval))
			if err != nil {
				t.Fatal(err)
			}
			browserCtx, stop := context.WithTimeout(ctx, 35*time.Second)
			defer stop()
			script := filepath.Join("..", "..", "scripts", "qa", "account_browser.mjs")
			command := exec.CommandContext(browserCtx, "node", script, chrome, server.URL, grant.userCode, "device")
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("browser QA failed: %v\n%s", err, output)
			} else {
				t.Log(strings.TrimSpace(string(output)))
			}
			secret, err := claimCLIGrant(ctx, db, grant.deviceCode, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if device, err := authenticateHubDevice(ctx, db, secret, cliDevice, time.Now()); err != nil || device.role != "owner" {
				t.Fatal("approved terminal did not inherit the verified account")
			}
		})
	}
}

func TestHubOIDCRejectsInsecureConfiguration(t *testing.T) {
	for _, origin := range []string{"http://hub.example", "https://hub.example/base", "https://hub.example/?x=1"} {
		if _, err := initHubOIDC(context.Background(), oidcSettings{issuer: "https://issuer.example", origin: origin, clientID: "muxd"}); err == nil {
			t.Fatalf("accepted origin %q", origin)
		}
	}
}

func TestAccountModeValidatesProxyAndHost(t *testing.T) {
	accounts := hubAccounts{host: "hub.example"}
	req := httptest.NewRequest(http.MethodGet, "http://hub.example/settings", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.RemoteAddr = "192.0.2.20:1234"
	if accounts.validRequest(req) {
		t.Fatal("trusted forwarded HTTPS from outside loopback")
	}
	req.RemoteAddr = "127.0.0.1:1234"
	if !accounts.validRequest(req) {
		t.Fatal("rejected HTTPS proxy on loopback")
	}
	req.Host = "unexpected.example"
	if accounts.validRequest(req) {
		t.Fatal("accepted unexpected Host header")
	}
	req.Host = "hub.example"
	req.Header.Del("X-Forwarded-Proto")
	if accounts.validRequest(req) {
		t.Fatal("accepted plaintext proxy request")
	}
}
