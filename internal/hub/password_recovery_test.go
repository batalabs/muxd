// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestIssuePasswordReset(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	db := openIdentityTestDB(t)
	ownerID, err := createPasswordOwner(ctx, db, "owner", "$argon2id$v=19$m=1024,t=1,p=1$x$y", now)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("issues a one-day reset link for an existing account", func(t *testing.T) {
		link, expires, err := IssuePasswordReset(ctx, db, "https://hub.example/", "Owner", now)
		if err != nil {
			t.Fatal(err)
		}
		secret, ok := strings.CutPrefix(link, "https://hub.example/reset/")
		if !ok || secret == "" {
			t.Fatalf("link = %q, want https://hub.example/reset/<secret>", link)
		}
		if got := expires.Sub(now); got != passwordResetLifetime {
			t.Fatalf("link lasts %v, want %v", got, passwordResetLifetime)
		}
		if valid, err := memberLinkValid(ctx, db, secret, "reset", now); err != nil || !valid {
			t.Fatalf("issued link is not a valid reset link: valid=%v err=%v", valid, err)
		}
	})
	t.Run("issues a reset link for an admin and a member too", func(t *testing.T) {
		for username, role := range map[string]string{"anna": roleAdmin, "mike": roleMember} {
			if _, err := admitHubMember(ctx, db, passwordIssuer, username, role); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO hub_auth_passwords(member_id,hash,updated_at) SELECT id,'h',0 FROM hub_auth_members WHERE subject=?", username); err != nil {
				t.Fatal(err)
			}
			if _, _, err := IssuePasswordReset(ctx, db, "https://hub.example", username, now); err != nil {
				t.Fatalf("%s (%s): %v", username, role, err)
			}
		}
	})
	t.Run("refuses an unknown username", func(t *testing.T) {
		_, _, err := IssuePasswordReset(ctx, db, "https://hub.example", "nobody", now)
		if err == nil || !strings.Contains(err.Error(), "no password account") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("refuses an invalid username", func(t *testing.T) {
		if _, _, err := IssuePasswordReset(ctx, db, "https://hub.example", "a b", now); err == nil {
			t.Fatal("expected an error for an invalid username")
		}
	})
	t.Run("refuses a removed member", func(t *testing.T) {
		if err := removeHubMember(ctx, db, ownerID, now); err != nil {
			t.Fatal(err)
		}
		_, _, err := IssuePasswordReset(ctx, db, "https://hub.example", "owner", now)
		if err == nil || !strings.Contains(err.Error(), "removed") {
			t.Fatalf("got %v", err)
		}
	})
}
