// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPasswordPages_Copy(t *testing.T) {
	tests := []struct {
		name       string
		page       passwordPage
		want, deny []string
	}{
		{"sign-in says how to recover a password", loginPage(false, "", ""),
			[]string{"Forgot your password? Ask a Hub admin to reset it."}, []string{"approve the terminal"}},
		{"sign-in for a terminal says why", loginPage(true, "", ""),
			[]string{"Sign in to approve the terminal", `name="device" value="1"`}, nil},
		{"a dead invite link offers sign-in",
			passwordPage{Title: "Join this Hub", Error: msgLinkInvalid, LinkHref: "/login", LinkLabel: "Sign in"},
			[]string{msgLinkInvalid, `<a href="/login">Sign in</a>`}, nil},
		{"owner setup shows the command as code", setupPage("", ""),
			[]string{"<code>muxd hub</code> printed"}, []string{"&lt;code&gt;"}},
		{"connect box on a Hub with its own CA mentions the fingerprint",
			passwordPage{Title: "Join", Connect: &connectBox{Command: "c", Code: "k", Pinned: true}},
			[]string{"certificate fingerprint"}, nil},
		{"connect box on a plain HTTP Hub does not",
			passwordPage{Title: "Join", Connect: &connectBox{Command: "c", Code: "k"}},
			[]string{"The code holds the Hub's address.</p>"}, []string{"fingerprint"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			renderPasswordPage(w, http.StatusOK, tc.page)
			body := w.Body.String()
			for _, s := range tc.want {
				if !strings.Contains(body, s) {
					t.Errorf("page lacks %q", s)
				}
			}
			for _, s := range tc.deny {
				if strings.Contains(body, s) {
					t.Errorf("page contains %q", s)
				}
			}
		})
	}
}

func TestDeviceApprovalPage_HasCancel(t *testing.T) {
	type page struct {
		Origin, Subject, Label, Code, Error string
		Approved                            bool
	}
	tests := []struct {
		name string
		data page
	}{
		{"entering a code", page{Origin: "https://hub.test", Subject: "alice"}},
		{"approving a terminal", page{Origin: "https://hub.test", Subject: "alice", Label: "laptop", Code: "ABCD-EFGH"}},
		{"approved", page{Origin: "https://hub.test", Subject: "alice", Approved: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			if err := deviceApprovalPage.Execute(&b, tc.data); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(b.String(), `<a class="back-link" href="/">Dashboard</a>`) {
				t.Fatal("no way back to the dashboard")
			}
			if !tc.data.Approved && !strings.Contains(b.String(), `<a class="btn" href="/">Cancel</a>`) {
				t.Fatal("the form has no Cancel")
			}
		})
	}
}
