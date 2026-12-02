// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestAdminSessionsReachEveryWorker checks that an admin, like the owner,
// uses every worker without grants: in the terminal, for Hub dispatch peers,
// and for hosted inference. Demotion takes that away at once.
func TestAdminSessionsReachEveryWorker(t *testing.T) {
	f := newDispatchFixture(t)
	admin, err := admitHubMember(f.ctx, f.h.db, f.h.accounts.issuer, "admin", roleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	_, adminCLI, err := issueMemberDevice(f.ctx, f.h.db, admin, cliDevice, "admin terminal", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	session := f.createSession(f.alpha, adminCLI)

	peers, err := f.client(f.alpha).Peers(f.ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range peers {
		names = append(names, p.Name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "bravo,charlie,delta" {
		t.Fatalf("admin peers = %v, want every other worker", names)
	}
	result, err := f.client(f.alpha).Dispatch(f.ctx, DispatchRequest{Session: session, Target: "charlie",
		Prompt: "use the Hub model", Model: f.hostedModelID})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DispatchCompleted || result.Text != "echo: use the Hub model via upstream-model" {
		t.Fatalf("admin hosted dispatch = %+v", result)
	}

	if err := setMemberRole(f.ctx, f.h.db, f.h.accounts.issuer, admin, roleAdmin, roleMember); err != nil {
		t.Fatal(err)
	}
	_, err = f.client(f.alpha).Peers(f.ctx, session)
	var refusal *HubRefusalError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusForbidden {
		t.Fatalf("a demoted admin's session still lists peers: %v", err)
	}
	f.api(http.MethodGet, "/api/account/nodes/"+f.bravo.ID+"/api/sessions", adminCLI, "", http.StatusNotFound)
}
