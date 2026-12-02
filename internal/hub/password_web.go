// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	msgWrongPassword  = "Wrong username or password."
	msgTooManyTries   = "Too many attempts. Try again in a few minutes."
	msgMemberRemoved  = "This account is no longer a member of this Hub."
	setupLimiterKey   = "#setup" // '#' cannot appear in a username
	maxPasswordFormSz = 4096
	maxConcurrentHash = 4
)

var (
	errWrongPassword = errors.New("wrong username or password")
	errMemberRemoved = errors.New("member removed")
)

// PasswordStart describes what the operator must do after password mode starts.
type PasswordStart struct {
	// SetupCode is set when the Hub has no owner yet. It is shown once and
	// only its digest is kept.
	SetupCode string
}

// passwordAuth holds the state of a Hub in built-in password mode.
type passwordAuth struct {
	params  argon2Params
	limiter signInLimiter
	slots   chan struct{} // bounds concurrent argon2 work (64 MiB each)

	setupMu     sync.Mutex
	setupDigest []byte // nil once an owner exists
}

// EnablePasswordAccounts prepares built-in username/password sign-in. The Hub
// listens on loopback behind an HTTPS reverse proxy for origin.
func (h *Hub) EnablePasswordAccounts(ctx context.Context, origin string) (PasswordStart, error) {
	parsed, err := h.checkAccountOrigin(origin)
	if err != nil {
		return PasswordStart{}, err
	}
	anyOwner, passwordOwner, err := hubOwnerState(ctx, h.db)
	if err != nil {
		return PasswordStart{}, fmt.Errorf("reading Hub owner: %w", err)
	}
	if anyOwner && !passwordOwner {
		return PasswordStart{}, errors.New("this Hub's owner signs in with OpenID Connect; keep the MUXD_HUB_OIDC_* settings to start it")
	}
	pa := &passwordAuth{params: defaultArgon2Params, slots: make(chan struct{}, maxConcurrentHash)}
	var start PasswordStart
	if !anyOwner {
		code, digest, err := newSetupCode()
		if err != nil {
			return PasswordStart{}, err
		}
		pa.setupDigest, start.SetupCode = digest, code
	}
	h.accounts = &hubAccounts{
		password: pa, issuer: passwordIssuer, modelSecrets: keyringModelSecrets{}, modelProvider: hostedUpstream, verifyModelKeys: true,
		origin: strings.TrimRight(origin, "/"), host: parsed.Host, mode: h.networkMode(),
	}
	h.bindForMode()
	return start, nil
}

// newSetupCode returns 12 base32 characters shown as XXXX-XXXX-XXXX (60 bits)
// and the digest of the normalized code.
func newSetupCode() (string, []byte, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", nil, fmt.Errorf("generate setup code: %w", err)
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:])[:12]
	digest := sha256.Sum256([]byte(code))
	return code[:4] + "-" + code[4:8] + "-" + code[8:], digest[:], nil
}

func setupCodeDigest(entered string) []byte {
	normalized := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(entered))
	digest := sha256.Sum256([]byte(normalized))
	return digest[:]
}

// setupPending reports whether the Hub is still waiting for its first owner.
func (p *passwordAuth) setupPending() bool {
	p.setupMu.Lock()
	defer p.setupMu.Unlock()
	return p.setupDigest != nil
}

func (p *passwordAuth) setupCodeMatches(entered string) bool {
	p.setupMu.Lock()
	defer p.setupMu.Unlock()
	return p.setupDigest != nil && subtle.ConstantTimeCompare(setupCodeDigest(entered), p.setupDigest) == 1
}

// acquire waits for an argon2 slot. The returned release must be called.
func (p *passwordAuth) acquire(ctx context.Context) (func(), error) {
	select {
	case p.slots <- struct{}{}:
		return func() { <-p.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *passwordAuth) hash(ctx context.Context, password string) (string, error) {
	release, err := p.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return hashPassword(password, p.params)
}

func (p *passwordAuth) verify(ctx context.Context, password, encoded string) (bool, error) {
	release, err := p.acquire(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return verifyPassword(password, encoded)
}

// checkCredentials returns the member ID for a correct username and password.
// An unknown username costs one decoy hash so timing does not reveal it.
func (p *passwordAuth) checkCredentials(ctx context.Context, h *Hub, username, password string) (string, error) {
	account, err := lookupPasswordAccount(ctx, h.db, username)
	if errors.Is(err, errHubCredential) {
		release, err := p.acquire(ctx)
		if err != nil {
			return "", err
		}
		burnPasswordHash(password, p.params)
		release()
		return "", errWrongPassword
	}
	if err != nil {
		return "", err
	}
	ok, err := p.verify(ctx, password, account.hash)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errWrongPassword
	}
	if account.revoked {
		return "", errMemberRemoved
	}
	return account.memberID, nil
}

type passwordField struct {
	ID, Label, Type, Value, Autocomplete, Help string
	Max                                        int
}

// passwordPage is a server-rendered form or notice. It needs no JavaScript.
type passwordPage struct {
	Title, Intro, Error, Notice, Action, Submit string
	// IntroHTML replaces Intro when the intro holds markup, such as a
	// command in <code>. Only fixed strings from this package go here.
	IntroHTML template.HTML
	// Hint is a short line under the form, such as how to recover a password.
	Hint                      string
	Back, LinkHref, LinkLabel string
	Device                    bool
	Fields                    []passwordField
	// Connect shows a new member how to connect their terminal.
	Connect *connectBox
}

// connectBox is the "Connect your terminal" box: the command to run and the
// connect code to paste. Neither holds a secret. Pinned says the code also
// carries a certificate fingerprint, which only a Hub with its own CA has.
type connectBox struct {
	Command, Code string
	Pinned        bool
}

var passwordFormTemplate = template.Must(template.New("password-form").Parse(simplePageHead + `{{define "title"}}{{.Title}}{{end}}
<div>{{if .Back}}<a class="back-link" href="{{.Back}}">Dashboard</a>{{end}}<h1>{{.Title}}</h1></div>
{{if .IntroHTML}}<p>{{.IntroHTML}}</p>{{else if .Intro}}<p>{{.Intro}}</p>{{end}}
{{if .Error}}<p class="notification notification-error" role="alert">{{.Error}}</p>{{end}}
{{if .Notice}}<p class="notification notification-success" role="status">{{.Notice}}</p>{{end}}
{{if .Fields}}<section class="card"><form method="post" action="{{.Action}}">
{{if .Device}}<input type="hidden" name="device" value="1">{{end}}
{{range .Fields}}<div class="field"><label class="field-label" for="{{.ID}}">{{.Label}}</label>
<input class="input" id="{{.ID}}" name="{{.ID}}" type="{{.Type}}" required maxlength="{{.Max}}" autocomplete="{{.Autocomplete}}"{{if .Value}} value="{{.Value}}"{{end}}>
{{if .Help}}<p class="field-help">{{.Help}}</p>{{end}}</div>
{{end}}<button class="btn btn-primary" type="submit">{{.Submit}}</button></form></section>{{end}}
{{if .Hint}}<p class="field-help">{{.Hint}}</p>{{end}}
{{if .LinkHref}}<p><a href="{{.LinkHref}}">{{.LinkLabel}}</a></p>{{end}}
{{with .Connect}}<section class="card"><h2>Connect your terminal</h2>
<p>After you create your account, run this on your computer:</p>
<pre class="connect-code">{{.Command}}</pre>
<p>Or run <code>muxd</code>, choose Connect to a Hub, and paste this connect code:</p>
<pre class="connect-code">{{.Code}}</pre>
<p class="field-help">{{if .Pinned}}The code holds the Hub's address and certificate fingerprint, so muxd checks it is talking to this Hub.{{else}}The code holds the Hub's address.{{end}}</p></section>{{end}}` + simplePageFoot))

func renderPasswordPage(w http.ResponseWriter, status int, page passwordPage) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// Chrome omits Origin on form POSTs from no-referrer documents; same-origin
	// keeps link secrets in the path away from other sites.
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	w.WriteHeader(status)
	_ = passwordFormTemplate.Execute(w, page)
}

func usernameField(value string, choosing bool) passwordField {
	field := passwordField{ID: "username", Label: "Username", Type: "text", Value: value, Autocomplete: "username", Max: 32}
	if choosing {
		field.Help = "3 to 32 characters: letters, digits, dots, underscores and hyphens."
	}
	return field
}

func newPasswordFields(prefix string) []passwordField {
	label := prefix + "password"
	if prefix == "" {
		label = "Password"
	}
	return []passwordField{
		{ID: "password", Label: label, Type: "password", Autocomplete: "new-password", Max: 256, Help: "At least 12 characters."},
		{ID: "confirm", Label: "Confirm " + strings.ToLower(prefix) + "password", Type: "password", Autocomplete: "new-password", Max: 256},
	}
}

// passwordFormRequest checks the Hub address and, for writes, the Origin, then
// parses a bounded form. It writes the error response itself.
func (h *Hub) passwordFormRequest(w http.ResponseWriter, r *http.Request) bool {
	if !h.accounts.validRequest(r) {
		http.Error(w, "Open the configured HTTPS Hub address", http.StatusForbidden)
		return false
	}
	if !h.accounts.browserWriteAllowed(r) {
		http.Error(w, "Invalid Hub request origin", http.StatusForbidden)
		return false
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, maxPasswordFormSz)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return false
		}
	}
	return true
}

func (h *Hub) startPasswordSession(w http.ResponseWriter, r *http.Request, memberID string, device bool) {
	_, secret, err := issueMemberDevice(r.Context(), h.db, memberID, browserDevice, browserDeviceLabel(r.UserAgent()), time.Now())
	if err != nil {
		http.Error(w, "Could not establish Hub session", http.StatusServiceUnavailable)
		return
	}
	h.accounts.setCookie(w, accountCookie, secret, int(browserLifetime.Seconds()))
	if device {
		http.Redirect(w, r, "/auth/device", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func loginPage(device bool, username, message string) passwordPage {
	page := passwordPage{Title: "Sign in", Action: "/login", Submit: "Sign in", Device: device, Error: message,
		Hint: "Forgot your password? Ask a Hub admin to reset it.",
		Fields: []passwordField{
			usernameField(username, false),
			{ID: "password", Label: "Password", Type: "password", Autocomplete: "current-password", Max: 256},
		}}
	if device {
		// Coming from a terminal's sign-in link: say why, since approving the terminal comes next.
		page.Intro = "Sign in to approve the terminal that is connecting to this Hub."
	}
	return page
}

// passwordLogin serves GET and POST /login in password mode.
func (h *Hub) passwordLogin(w http.ResponseWriter, r *http.Request) {
	if !h.passwordFormRequest(w, r) {
		return
	}
	pa := h.accounts.password
	if r.Method != http.MethodPost {
		device := r.URL.Query().Get("device") == "1"
		if _, err := h.browserPrincipal(r); err == nil {
			target := map[bool]string{true: "/auth/device", false: "/"}[device]
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		if pa.setupPending() {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		renderPasswordPage(w, http.StatusOK, loginPage(device, "", ""))
		return
	}
	device := r.PostForm.Get("device") == "1"
	entered := strings.TrimSpace(r.PostForm.Get("username"))
	key := strings.ToLower(entered)
	if len(key) > 33 {
		key = key[:33] // longer than any username; bounds limiter keys
	}
	now := time.Now()
	pa.limiter.throttle(r.Context(), now)
	if pa.limiter.locked(key, now) {
		renderPasswordPage(w, http.StatusTooManyRequests, loginPage(device, entered, msgTooManyTries))
		return
	}
	memberID, err := pa.checkCredentials(r.Context(), h, key, r.PostForm.Get("password"))
	switch {
	case errors.Is(err, errWrongPassword):
		pa.limiter.fail(key, now)
		renderPasswordPage(w, http.StatusUnauthorized, loginPage(device, entered, msgWrongPassword))
	case errors.Is(err, errMemberRemoved):
		renderPasswordPage(w, http.StatusForbidden, loginPage(device, entered, msgMemberRemoved))
	case err != nil:
		http.Error(w, "Hub sign-in is temporarily unavailable", http.StatusServiceUnavailable)
	default:
		pa.limiter.succeed(key)
		h.startPasswordSession(w, r, memberID, device)
	}
}

func setupPage(username, message string) passwordPage {
	return passwordPage{Title: "Create the Hub owner", Action: "/setup", Submit: "Create owner", Error: message,
		IntroHTML: "Enter the setup code that <code>muxd hub</code> printed when it started, then choose the owner's username and password.",
		Fields: append([]passwordField{
			{ID: "code", Label: "Setup code", Type: "text", Autocomplete: "off", Max: 20},
			usernameField(username, true),
		}, newPasswordFields("")...)}
}

// passwordSetup serves GET and POST /setup, which creates the first owner.
func (h *Hub) passwordSetup(w http.ResponseWriter, r *http.Request) {
	if !h.passwordFormRequest(w, r) {
		return
	}
	pa := h.accounts.password
	if !pa.setupPending() {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodPost {
		renderPasswordPage(w, http.StatusOK, setupPage("", ""))
		return
	}
	entered := r.PostForm.Get("username")
	now := time.Now()
	pa.limiter.throttle(r.Context(), now)
	if pa.limiter.locked(setupLimiterKey, now) {
		renderPasswordPage(w, http.StatusTooManyRequests, setupPage(entered, msgTooManyTries))
		return
	}
	if !pa.setupCodeMatches(r.PostForm.Get("code")) {
		pa.limiter.fail(setupLimiterKey, now)
		renderPasswordPage(w, http.StatusUnauthorized, setupPage(entered, "That setup code is not right. Use the code muxd hub printed most recently."))
		return
	}
	username, err := normalizeUsername(entered)
	if err == nil {
		err = checkPassword(r.PostForm.Get("password"), r.PostForm.Get("confirm"), username)
	}
	if err != nil {
		renderPasswordPage(w, http.StatusBadRequest, setupPage(entered, err.Error()))
		return
	}
	hash, err := pa.hash(r.Context(), r.PostForm.Get("password"))
	if err != nil {
		http.Error(w, "Could not create the owner", http.StatusServiceUnavailable)
		return
	}
	memberID, err := h.claimSetup(r.Context(), r.PostForm.Get("code"), username, hash)
	if errors.Is(err, errOwnerExists) || errors.Is(err, errHubCredential) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		http.Error(w, "Could not create the owner", http.StatusServiceUnavailable)
		return
	}
	pa.limiter.succeed(setupLimiterKey)
	h.startPasswordSession(w, r, memberID, false)
}

// claimSetup uses the setup code once: the owner is created and the code is
// forgotten under one lock, so two concurrent submissions cannot both succeed.
func (h *Hub) claimSetup(ctx context.Context, code, username, hash string) (string, error) {
	pa := h.accounts.password
	pa.setupMu.Lock()
	defer pa.setupMu.Unlock()
	if pa.setupDigest == nil || subtle.ConstantTimeCompare(setupCodeDigest(code), pa.setupDigest) != 1 {
		return "", errHubCredential
	}
	id, err := createPasswordOwner(ctx, h.db, username, hash, time.Now())
	if err == nil || errors.Is(err, errOwnerExists) {
		pa.setupDigest = nil
	}
	return id, err
}
