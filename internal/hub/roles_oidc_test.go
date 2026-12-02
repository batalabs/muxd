// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestOIDCMembersRoles checks the role model on an OpenID Connect Hub: the
// configured owner stays the owner and admins are members it promotes.
func TestOIDCMembersRoles(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	h := NewHub(db, nil, nil, "legacy-oidc-roles")
	h.plainPages = true // this test reads the server-rendered page
	h.accounts = &hubAccounts{issuer: "https://issuer.example"}
	routes := http.NewServeMux()
	h.registerRoutes(routes)
	server := httptest.NewTLSServer(routes)
	t.Cleanup(server.Close)
	h.accounts.origin = server.URL
	h.accounts.host = strings.TrimPrefix(server.URL, "https://")

	ids, cookies := map[string]string{}, map[string]string{}
	for subject, role := range map[string]string{"owner-sub": roleOwner, "admin-sub": roleAdmin, "member-sub": roleMember, "other-sub": roleMember} {
		id, err := admitHubMember(ctx, db, h.accounts.issuer, subject, role)
		if err != nil {
			t.Fatal(err)
		}
		_, secret, err := issueMemberDevice(ctx, db, id, browserDevice, "Browser", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		ids[subject], cookies[subject] = id, secret
	}
	call := func(method, path, as string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Cookie", accountCookie+"="+cookies[as])
		req.Header.Set("Origin", server.URL)
		resp, err := server.Client().Transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	status, body := call(http.MethodGet, "/access/members", "owner-sub")
	if status != http.StatusOK {
		t.Fatalf("owner Members = HTTP %d", status)
	}
	for user, want := range map[string]string{"owner-sub": ">Owner</span>", "admin-sub": ">Admin</span>", "member-sub": ">Member</span>"} {
		if row := memberRow(t, body, user); !strings.Contains(row, want) {
			t.Fatalf("row %s lacks %s: %s", user, want, row)
		}
	}
	if row := memberRow(t, body, "member-sub"); !strings.Contains(row, "Make admin") || strings.Contains(row, "Reset password") {
		t.Fatalf("OIDC member row for the owner: %s", row)
	}
	if strings.Contains(body, "Create invite link") {
		t.Fatal("an OpenID Connect Hub offered password invite links")
	}
	status, body = call(http.MethodGet, "/access/members", "admin-sub")
	if status != http.StatusOK || strings.Contains(memberRow(t, body, "owner-sub"), "<form") || strings.Contains(body, "Make admin") {
		t.Fatalf("admin Members = HTTP %d: %s", status, body)
	}
	if status, _ := call(http.MethodGet, "/access/members", "member-sub"); status != http.StatusForbidden {
		t.Fatalf("member Members = HTTP %d", status)
	}

	for _, tt := range []struct {
		name, as, path string
		want           int
	}{
		{"admin cannot promote", "admin-sub", "/access/members/" + ids["member-sub"] + "/admin", http.StatusForbidden},
		{"admin cannot remove the owner", "admin-sub", "/access/members/" + ids["owner-sub"] + "/revoke", http.StatusForbidden},
		{"admin removes a member", "admin-sub", "/access/members/" + ids["other-sub"] + "/revoke", http.StatusSeeOther},
		{"owner promotes a member", "owner-sub", "/access/members/" + ids["member-sub"] + "/admin", http.StatusSeeOther},
		{"owner cannot remove themselves", "owner-sub", "/access/members/" + ids["owner-sub"] + "/revoke", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if status, body := call(http.MethodPost, tt.path, tt.as); status != tt.want {
				t.Fatalf("POST %s as %s = HTTP %d, want %d: %s", tt.path, tt.as, status, tt.want, body)
			}
		})
	}
	var role string
	if err := db.QueryRow("SELECT role FROM hub_auth_members WHERE id=?", ids["member-sub"]).Scan(&role); err != nil || role != roleAdmin {
		t.Fatalf("promoted OIDC member role = %q, %v", role, err)
	}
	// The newly promoted admin sees every worker page like the owner.
	if status, _ := call(http.MethodGet, "/access/workers", "member-sub"); status != http.StatusOK {
		t.Fatalf("promoted admin Worker access = HTTP %d", status)
	}
}
