// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"net/http"
	"time"
)

const msgLinkInvalid = "This invite link is no longer valid. Ask the Hub owner or an admin for a new one."
const msgResetInvalid = "This password reset link is no longer valid. Ask the Hub owner or an admin for a new one."

func (h *Hub) joinPage(secret, username, message string) passwordPage {
	command, code := h.connectDetails()
	return passwordPage{Title: "Join this Hub", Action: "/join/" + secret, Submit: "Create account", Error: message,
		Intro:   "Choose the username and password you will use to sign in to this Hub.",
		Fields:  append([]passwordField{usernameField(username, true)}, newPasswordFields("")...),
		Connect: &connectBox{Command: command, Code: code, Pinned: h.connectFingerprint() != ""}}
}

// passwordJoin serves GET and POST /join/{secret}: an invited person creates
// their member account.
func (h *Hub) passwordJoin(w http.ResponseWriter, r *http.Request) {
	if !h.passwordFormRequest(w, r) {
		return
	}
	secret := r.PathValue("secret")
	valid, err := memberLinkValid(r.Context(), h.db, secret, "invite", time.Now())
	if err != nil {
		http.Error(w, "Invite links are temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if !valid {
		renderPasswordPage(w, http.StatusGone, passwordPage{Title: "Join this Hub", Error: msgLinkInvalid, LinkHref: "/login", LinkLabel: "Sign in"})
		return
	}
	if r.Method != http.MethodPost {
		renderPasswordPage(w, http.StatusOK, h.joinPage(secret, "", ""))
		return
	}
	entered := r.PostForm.Get("username")
	username, err := normalizeUsername(entered)
	if err == nil {
		err = checkPassword(r.PostForm.Get("password"), r.PostForm.Get("confirm"), username)
	}
	if err != nil {
		renderPasswordPage(w, http.StatusBadRequest, h.joinPage(secret, entered, err.Error()))
		return
	}
	hash, err := h.accounts.password.hash(r.Context(), r.PostForm.Get("password"))
	if err != nil {
		http.Error(w, "Could not create the account", http.StatusServiceUnavailable)
		return
	}
	memberID, err := joinWithInvite(r.Context(), h.db, secret, username, hash, time.Now())
	switch {
	case errors.Is(err, errUsernameTaken):
		renderPasswordPage(w, http.StatusConflict, h.joinPage(secret, entered, err.Error()))
	case errors.Is(err, errHubCredential):
		renderPasswordPage(w, http.StatusGone, passwordPage{Title: "Join this Hub", Error: msgLinkInvalid, LinkHref: "/login", LinkLabel: "Sign in"})
	case err != nil:
		http.Error(w, "Could not create the account", http.StatusServiceUnavailable)
	default:
		h.startPasswordSession(w, r, memberID, false)
	}
}

func resetPage(secret, message string) passwordPage {
	return passwordPage{Title: "Choose a new password", Action: "/reset/" + secret, Submit: "Change password", Error: message,
		Intro: "Changing your password signs you out of every browser and terminal.", Fields: newPasswordFields("New ")}
}

// passwordReset serves GET and POST /reset/{secret}.
func (h *Hub) passwordReset(w http.ResponseWriter, r *http.Request) {
	if !h.passwordFormRequest(w, r) {
		return
	}
	secret := r.PathValue("secret")
	// The username is for the password policy; looking it up does not use the link.
	username, err := resetLinkUsername(r.Context(), h.db, secret, time.Now())
	if errors.Is(err, errHubCredential) {
		renderPasswordPage(w, http.StatusGone, passwordPage{Title: "Choose a new password", Error: msgResetInvalid, LinkHref: "/login", LinkLabel: "Sign in"})
		return
	}
	if err != nil {
		http.Error(w, "Password reset is temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost {
		renderPasswordPage(w, http.StatusOK, resetPage(secret, ""))
		return
	}
	if err := checkPassword(r.PostForm.Get("password"), r.PostForm.Get("confirm"), username); err != nil {
		renderPasswordPage(w, http.StatusBadRequest, resetPage(secret, err.Error()))
		return
	}
	hash, err := h.accounts.password.hash(r.Context(), r.PostForm.Get("password"))
	if err != nil {
		http.Error(w, "Could not change the password", http.StatusServiceUnavailable)
		return
	}
	err = resetWithLink(r.Context(), h.db, secret, hash, time.Now())
	switch {
	case errors.Is(err, errHubCredential):
		renderPasswordPage(w, http.StatusGone, passwordPage{Title: "Choose a new password", Error: msgResetInvalid, LinkHref: "/login", LinkLabel: "Sign in"})
	case err != nil:
		http.Error(w, "Could not change the password", http.StatusServiceUnavailable)
	default:
		h.accounts.password.limiter.succeed(username)
		renderPasswordPage(w, http.StatusOK, passwordPage{Title: "Password changed", Notice: "Password changed. Sign in again.",
			LinkHref: "/login", LinkLabel: "Sign in"})
	}
}

func changePasswordPage(message, notice string) passwordPage {
	page := passwordPage{Title: "Change password", Back: "/", Action: "/access/password", Submit: "Change password",
		Error: message, Notice: notice, Intro: "Changing your password signs out your other browsers and terminals.",
		Fields: append([]passwordField{{ID: "current", Label: "Current password", Type: "password",
			Autocomplete: "current-password", Max: 256}}, newPasswordFields("New ")...)}
	return page
}

// passwordView is the Change password page in the dashboard. It holds no
// password, only the notice after a change.
type passwordView struct{ Page, Version, Notice string }

// accountPassword serves GET and POST /access/password for the signed-in
// account. The React page posts with Accept: application/json and gets
// {"Error": message} with the plain form's status, or the page data.
func (h *Hub) accountPassword(w http.ResponseWriter, r *http.Request, device hubDevice) {
	pa := h.accounts.password
	asJSON := wantsJSON(r)
	fail := func(status int, message string) {
		if asJSON {
			actionFailed(w, r, status, message)
			return
		}
		renderPasswordPage(w, status, changePasswordPage(message, ""))
	}
	username, current, err := passwordAccountByID(r.Context(), h.db, device.memberID)
	if errors.Is(err, errHubCredential) {
		actionFailed(w, r, http.StatusNotFound, "This account has no Hub password")
		return
	}
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Password change is temporarily unavailable")
		return
	}
	view := passwordView{Page: "change_password", Version: h.version}
	if r.Method != http.MethodPost {
		switch {
		case asJSON:
			writePageJSON(w, view)
		case h.reactPages():
			h.renderAccessShell(w, r, view.Page, "Change password", view, !canAdminister(device.role))
		default:
			renderPasswordPage(w, http.StatusOK, changePasswordPage("", ""))
		}
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPasswordFormSz)
	if err := r.ParseForm(); err != nil {
		actionFailed(w, r, http.StatusBadRequest, "Invalid form")
		return
	}
	now := time.Now()
	pa.limiter.throttle(r.Context(), now)
	if pa.limiter.locked(username, now) {
		fail(http.StatusTooManyRequests, msgTooManyTries)
		return
	}
	ok, err := pa.verify(r.Context(), r.PostForm.Get("current"), current)
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Password change is temporarily unavailable")
		return
	}
	if !ok {
		pa.limiter.fail(username, now)
		fail(http.StatusUnauthorized, "The current password is wrong.")
		return
	}
	if err := checkPassword(r.PostForm.Get("password"), r.PostForm.Get("confirm"), username); err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	hash, err := pa.hash(r.Context(), r.PostForm.Get("password"))
	if err == nil {
		err = changePassword(r.Context(), h.db, device.memberID, device.id, hash, now)
	}
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not change the password")
		return
	}
	pa.limiter.succeed(username)
	view.Notice = "Password changed. Your other browsers and terminals were signed out."
	if asJSON {
		writePageJSON(w, view)
		return
	}
	renderPasswordPage(w, http.StatusOK, changePasswordPage("", view.Notice))
}

func (h *Hub) createMemberInvite(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	link, err := issueMemberLink(r.Context(), h.db, "invite", "", time.Now())
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not create an invite link")
		return
	}
	h.membersPage(w, r, actor, &createdMemberLink{URL: h.accounts.origin + "/join/" + link.secret, Lifetime: "7 days"})
}

func (h *Hub) revokeMemberInviteLink(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	if err := revokeMemberInvite(r.Context(), h.db, r.PathValue("id"), time.Now()); err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not revoke the invite link")
		return
	}
	h.membersDone(w, r, actor, "invite_revoked")
}

// createMemberReset serves POST /access/members/{id}/reset. The owner resets
// admins and members, an admin resets members; the owner's own recovery path
// is muxd hub reset-password on the Hub's computer.
func (h *Hub) createMemberReset(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	m, ok := h.manageableMember(w, r, actor)
	if !ok {
		return
	}
	if m.removed {
		actionNotFound(w, r, "Readmit "+m.subject+" before resetting their password")
		return
	}
	link, err := issueMemberLink(r.Context(), h.db, "reset", m.id, time.Now())
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not create a reset link")
		return
	}
	h.membersPage(w, r, actor, &createdMemberLink{URL: h.accounts.origin + "/reset/" + link.secret, Username: m.subject, Lifetime: "24 hours"})
}

// registerPasswordRoutes adds the built-in account pages. GET handlers never
// change state; every POST passes the Hub Origin check.
func (h *Hub) registerPasswordRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /setup", h.passwordSetup)
	mux.HandleFunc("POST /setup", h.passwordSetup)
	mux.HandleFunc("GET /join/{secret}", h.passwordJoin)
	mux.HandleFunc("POST /join/{secret}", h.passwordJoin)
	mux.HandleFunc("GET /reset/{secret}", h.passwordReset)
	mux.HandleFunc("POST /reset/{secret}", h.passwordReset)
	mux.HandleFunc("GET /access/password", h.withAccountBrowser(h.accountPassword))
	mux.HandleFunc("POST /access/password", h.withAccountBrowser(h.accountPassword))
	mux.HandleFunc("POST /access/members/invite", h.withAdministrator(h.createMemberInvite))
	mux.HandleFunc("POST /access/members/invites/{id}/revoke", h.withAdministrator(h.revokeMemberInviteLink))
	mux.HandleFunc("POST /access/members/{id}/reset", h.withAdministrator(h.createMemberReset))
}
