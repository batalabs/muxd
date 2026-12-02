// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (h *Hub) accountRoute(w http.ResponseWriter, r *http.Request) bool {
	if h.accounts == nil {
		http.NotFound(w, r)
		return false
	}
	if !h.accounts.validRequest(r) {
		http.Error(w, "Open the configured HTTPS Hub address", http.StatusForbidden)
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	return true
}

func (h *Hub) beginCLISignIn(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var input struct{ Label string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input); err != nil || len(input.Label) > 120 || strings.TrimSpace(input.Label) == "" {
		http.Error(w, "Invalid terminal name", http.StatusBadRequest)
		return
	}
	grant, err := beginCLIGrant(r.Context(), h.db, input.Label, clientKey(r, h.accounts.trustsForwardedFor()), time.Now())
	if errors.Is(err, errCLIClientLimit) {
		w.Header().Set("Retry-After", strconv.Itoa(int(cliGrantLifetime.Seconds())))
		http.Error(w, "Too many pending terminal sign-ins from this address. Finish one or wait a few minutes.", http.StatusTooManyRequests)
		return
	}
	if errors.Is(err, errCLIGrantLimit) {
		w.Header().Set("Retry-After", strconv.Itoa(int(cliGrantLifetime.Seconds())))
		http.Error(w, "Too many pending terminal sign-ins", http.StatusTooManyRequests)
		return
	}
	if err != nil {
		http.Error(w, "Could not create terminal sign-in", http.StatusServiceUnavailable)
		return
	}
	writeHubJSON(w, http.StatusCreated, map[string]any{
		"device_code": grant.deviceCode, "user_code": grant.userCode, "verification_uri": h.accounts.origin + "/auth/device",
		"expires_in": int(cliGrantLifetime.Seconds()), "interval": int(cliPollInterval.Seconds()),
	})
}

func (h *Hub) pollCLISignIn(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var input struct {
		DeviceCode string `json:"device_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input); err != nil {
		http.Error(w, "Invalid terminal sign-in request", http.StatusBadRequest)
		return
	}
	secret, err := claimCLIGrant(r.Context(), h.db, input.DeviceCode, time.Now())
	switch {
	case errors.Is(err, errCLIPending):
		w.WriteHeader(http.StatusAccepted)
	case errors.Is(err, errCLIPollInterval):
		w.Header().Set("Retry-After", strconv.Itoa(int(cliPollInterval.Seconds())))
		w.WriteHeader(http.StatusTooManyRequests)
	case errors.Is(err, errHubCredential):
		http.Error(w, "Terminal sign-in expired or has already been used", http.StatusUnauthorized)
	case err != nil:
		http.Error(w, "Could not verify terminal sign-in", http.StatusServiceUnavailable)
	default:
		writeHubJSON(w, http.StatusOK, map[string]string{"credential": secret})
	}
}

func (h *Hub) endCLISignIn(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	device, err := authenticateHubDevice(r.Context(), h.db, accountBearer(r), cliDevice, time.Now())
	if errors.Is(err, errHubCredential) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if err == nil {
		err = revokeHubDevice(r.Context(), h.db, device.id, time.Now())
	}
	if err != nil {
		http.Error(w, "Could not revoke terminal sign-in", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) checkCLISignIn(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	now := time.Now()
	device, err := authenticateHubDevice(r.Context(), h.db, accountBearer(r), cliDevice, now)
	if err == nil {
		err = renewHubDevice(r.Context(), h.db, device, now)
	}
	if errors.Is(err, errHubCredential) {
		w.WriteHeader(http.StatusUnauthorized)
	} else if err != nil {
		http.Error(w, "Could not verify terminal sign-in", http.StatusServiceUnavailable)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

var deviceApprovalPage = template.Must(template.New("device").Parse(simplePageHead + `{{define "title"}}Connect a terminal{{end}}
<div><a class="back-link" href="/">Dashboard</a><h1>Connect a terminal</h1></div>
<section class="card">
<ul class="list">
<li><span class="muted">Hub</span><span>{{.Origin}}</span></li>
<li><span class="muted">Signed in as</span><span>{{.Subject}}</span></li>
{{if .Label}}<li><span class="muted">Terminal</span><span>{{.Label}}</span></li>{{end}}
</ul>
</section>
{{if .Error}}<p class="notification notification-error" role="alert">{{.Error}}</p>{{end}}
{{if .Approved}}<p class="notification notification-success" role="status">Terminal approved. Return to muxd.</p>
{{else if .Label}}
<section class="card">
<form method="post" action="/auth/device/approve">
<p class="muted">Approve only if you just ran <code>muxd setup</code> or <code>muxd login</code> and it showed this terminal.</p>
<input type="hidden" name="code" value="{{.Code}}">
<div class="form-actions"><button class="btn btn-primary" type="submit">Approve terminal</button><a class="btn" href="/">Cancel</a></div></form>
</section>
{{else}}
<section class="card">
<form method="post" action="/auth/device">
<div class="field"><label class="field-label" for="code">Code displayed by muxd</label>
<input id="code" name="code" class="input" type="text" required maxlength="20" autocomplete="off" value="{{.Code}}"></div>
<div class="form-actions"><button class="btn btn-primary" type="submit">Review terminal</button><a class="btn" href="/">Cancel</a></div></form>
</section>
{{end}}` + simplePageFoot))

func (h *Hub) browserDeviceApproval(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	if !h.accounts.browserWriteAllowed(r) {
		http.Error(w, "Invalid Hub request origin", http.StatusForbidden)
		return
	}
	browser, err := h.browserPrincipal(r)
	if errors.Is(err, errHubCredential) && r.Method == http.MethodGet {
		http.Redirect(w, r, "/login?device=1", http.StatusSeeOther)
		return
	}
	if err != nil {
		http.Error(w, "Hub sign-in required", http.StatusUnauthorized)
		return
	}
	page := struct {
		Origin, Subject, Label, Code, Error string
		Approved                            bool
	}{Origin: h.accounts.origin}
	err = h.db.QueryRowContext(r.Context(), "SELECT subject FROM hub_auth_members WHERE id = ? AND revoked_at IS NULL", browser.memberID).Scan(&page.Subject)
	if err != nil {
		http.Error(w, "Hub membership unavailable", http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid approval", http.StatusBadRequest)
			return
		}
		page.Code = r.PostForm.Get("code")
		if r.URL.Path == "/auth/device/approve" {
			err = approveCLIGrant(r.Context(), h.db, page.Code, browser.memberID, time.Now())
			page.Approved = err == nil
		} else {
			page.Label, err = cliGrantLabel(r.Context(), h.db, page.Code, time.Now())
		}
		if err != nil {
			// Show the code form again, so a mistyped code can be corrected.
			page.Label, page.Error = "", "That code has expired, was already approved, or is mistyped. Check the code muxd shows, or run muxd login again."
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Chrome suppresses the Origin header on form POSTs from no-referrer documents.
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	if page.Error != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	_ = deviceApprovalPage.Execute(w, page)
}
