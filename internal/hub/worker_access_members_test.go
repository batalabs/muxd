// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"testing"
	"time"
)

// The Grant access field suggests members only: owners and admins already
// see every worker, and removed members cannot be granted anything.
func TestWorkerAccessSuggestsMembersOnly(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	for _, name := range []string{"bob", "alice", "carol", "dave"} {
		f.join(f.createLink(owner, "/access/members/invite"), name, name+" password 1")
	}
	if _, err := f.db.Exec("UPDATE hub_auth_members SET role='admin' WHERE subject='carol'"); err != nil {
		t.Fatal(err)
	}
	if err := removeHubMember(context.Background(), f.db, f.memberID("dave"), time.Now()); err != nil {
		t.Fatal(err)
	}
	status, body := f.getJSON(owner, "/access/workers")
	if status != 200 {
		t.Fatalf("HTTP %d: %s", status, body)
	}
	var view workerAccessView
	decodeJSON(t, body, &view)
	var names []string
	for _, m := range view.Members {
		if m.ID == "" {
			t.Fatalf("member without an ID: %+v", m)
		}
		names = append(names, m.Name)
	}
	if len(names) != 2 || names[0] != "alice" || names[1] != "bob" {
		t.Fatalf("suggested members = %v, want [alice bob] (no owner, admin or removed member)", names)
	}
}
