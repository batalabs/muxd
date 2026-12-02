// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanAdminister(t *testing.T) {
	tests := []struct {
		role string
		want bool
	}{
		{"owner", true},
		{"admin", true},
		{"member", false},
		{"", false},
		{"Owner", false},
		{"ADMIN", false},
	}
	for _, tt := range tests {
		t.Run("role "+tt.role, func(t *testing.T) {
			if got := canAdminister(tt.role); got != tt.want {
				t.Fatalf("canAdminister(%q) = %v, want %v", tt.role, got, tt.want)
			}
		})
	}
}

// The SQL list of administrator roles must accept exactly the roles that
// canAdminister accepts, so the two checks cannot drift apart.
func TestAdministratorRolesSQLMatchesCanAdminister(t *testing.T) {
	db := openIdentityTestDB(t)
	for _, role := range []string{"owner", "admin", "member", "", "Owner"} {
		var got bool
		if err := db.QueryRow("SELECT ? IN "+administratorRolesSQL, role).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != canAdminister(role) {
			t.Fatalf("SQL accepts %q = %v, canAdminister = %v", role, got, canAdminister(role))
		}
	}
}

func TestCanManageMember(t *testing.T) {
	tests := []struct {
		actor, target string
		want          bool
	}{
		{"owner", "member", true},
		{"owner", "admin", true},
		{"owner", "owner", false},
		{"admin", "member", true},
		{"admin", "admin", false},
		{"admin", "owner", false},
		{"member", "member", false},
		{"member", "admin", false},
		{"member", "owner", false},
		{"", "member", false},
	}
	for _, tt := range tests {
		t.Run(tt.actor+" manages "+tt.target, func(t *testing.T) {
			if got := canManageMember(tt.actor, tt.target); got != tt.want {
				t.Fatalf("canManageMember(%q, %q) = %v, want %v", tt.actor, tt.target, got, tt.want)
			}
		})
	}
}

func TestCanChangeRoles(t *testing.T) {
	for role, want := range map[string]bool{"owner": true, "admin": false, "member": false, "": false} {
		if got := canChangeRoles(role); got != want {
			t.Fatalf("canChangeRoles(%q) = %v, want %v", role, got, want)
		}
	}
}

// oldIdentitySchema is hub_auth_members and the tables that reference it as
// releases before the admin role created them.
const oldIdentitySchema = `
 CREATE TABLE hub_auth_members (
  id TEXT PRIMARY KEY,
  issuer TEXT NOT NULL,
  subject TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('owner', 'member')),
  revoked_at INTEGER,
  UNIQUE (issuer, subject)
 );
 CREATE TABLE hub_auth_workers (id TEXT PRIMARY KEY, name TEXT NOT NULL, enrolled_at INTEGER NOT NULL);
 CREATE TABLE hub_auth_devices (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('browser', 'cli', 'worker')),
  label TEXT NOT NULL,
  member_id TEXT REFERENCES hub_auth_members(id),
  worker_id TEXT REFERENCES hub_auth_workers(id),
  digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER,
  CHECK ((kind = 'worker' AND worker_id IS NOT NULL AND member_id IS NULL)
      OR (kind IN ('browser', 'cli') AND member_id IS NOT NULL AND worker_id IS NULL))
 );
 CREATE INDEX hub_auth_devices_member ON hub_auth_devices (member_id);
 CREATE TABLE hub_auth_worker_grants (
  member_id TEXT NOT NULL REFERENCES hub_auth_members(id),
  worker_id TEXT NOT NULL REFERENCES hub_auth_workers(id),
  PRIMARY KEY(member_id, worker_id)
 );
 CREATE TABLE hub_auth_passwords (
  member_id TEXT PRIMARY KEY REFERENCES hub_auth_members(id),
  hash TEXT NOT NULL,
  updated_at INTEGER NOT NULL
 );
 CREATE INDEX hub_auth_members_role ON hub_auth_members (role);
 CREATE TRIGGER hub_auth_members_keep_owner BEFORE DELETE ON hub_auth_members
  WHEN old.role = 'owner' BEGIN SELECT RAISE(ABORT, 'owner'); END;
 INSERT INTO hub_auth_members VALUES
  ('m-owner', 'muxd', 'owner', 'owner', NULL),
  ('m-bob', 'muxd', 'bob', 'member', NULL),
  ('m-gone', 'muxd', 'gone', 'member', 1234);
 INSERT INTO hub_auth_workers VALUES ('w-1', 'alpha', 1);
 INSERT INTO hub_auth_devices VALUES
  ('d-owner', 'browser', 'Browser', 'm-owner', NULL, zeroblob(32), 1, 9, NULL),
  ('d-bob', 'cli', 'Terminal', 'm-bob', NULL, randomblob(32), 1, 9, NULL);
 INSERT INTO hub_auth_worker_grants VALUES ('m-bob', 'w-1');
 INSERT INTO hub_auth_passwords VALUES ('m-owner', 'hash-owner', 1), ('m-bob', 'hash-bob', 1);
`

func openOldIdentityDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hub.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(oldIdentitySchema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMigrateMemberRolesFromOldSchema(t *testing.T) {
	ctx := context.Background()
	db := openOldIdentityDB(t)
	if _, err := db.Exec("UPDATE hub_auth_members SET role='admin' WHERE id='m-bob'"); err == nil {
		t.Fatal("the old schema accepted the admin role; the fixture does not reproduce it")
	}
	// Run twice: the second run must find the new schema and do nothing.
	for run := 1; run <= 2; run++ {
		if err := migrateHub(db); err != nil {
			t.Fatalf("migration run %d: %v", run, err)
		}
	}

	t.Run("keeps every member row", func(t *testing.T) {
		rows, err := db.Query("SELECT id, issuer, subject, role, coalesce(revoked_at, 0) FROM hub_auth_members ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id, issuer, subject, role string
			var revoked int64
			if err := rows.Scan(&id, &issuer, &subject, &role, &revoked); err != nil {
				t.Fatal(err)
			}
			got = append(got, strings.Join([]string{id, issuer, subject, role}, "/")+"@"+map[bool]string{true: "revoked", false: "active"}[revoked != 0])
		}
		want := "m-bob/muxd/bob/member@active,m-gone/muxd/gone/member@revoked,m-owner/muxd/owner/owner@active"
		if strings.Join(got, ",") != want {
			t.Fatalf("members = %v, want %s", got, want)
		}
	})
	t.Run("accepts the admin role and still rejects unknown roles", func(t *testing.T) {
		if err := setMemberRole(ctx, db, "muxd", "m-bob", roleMember, roleAdmin); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE hub_auth_members SET role='superuser' WHERE id='m-bob'"); err == nil {
			t.Fatal("an unknown role was accepted")
		}
	})
	t.Run("keeps foreign keys intact and enforced", func(t *testing.T) {
		var on int
		if err := db.QueryRow("PRAGMA foreign_keys").Scan(&on); err != nil || on != 1 {
			t.Fatalf("foreign_keys = %d, %v; want 1", on, err)
		}
		rows, err := db.Query("PRAGMA foreign_key_check")
		if err != nil {
			t.Fatal(err)
		}
		if rows.Next() {
			t.Fatal("foreign_key_check reported a violation")
		}
		rows.Close()
		var joined int
		if err := db.QueryRow(`SELECT count(*) FROM hub_auth_devices d JOIN hub_auth_members m ON m.id=d.member_id`).Scan(&joined); err != nil || joined != 2 {
			t.Fatalf("devices joined to members = %d, %v", joined, err)
		}
		if _, err := db.Exec("INSERT INTO hub_auth_passwords VALUES ('no-such-member', 'h', 1)"); err == nil {
			t.Fatal("a password for a missing member was accepted")
		}
		if _, err := db.Exec("UPDATE hub_auth_members SET revoked_at=NULL WHERE id='m-gone'"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("recreates indexes and triggers", func(t *testing.T) {
		var index, trigger int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='index' AND name='hub_auth_members_role'").Scan(&index); err != nil || index != 1 {
			t.Fatalf("role index = %d, %v", index, err)
		}
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name='hub_auth_members_keep_owner'").Scan(&trigger); err != nil || trigger != 1 {
			t.Fatalf("owner trigger = %d, %v", trigger, err)
		}
	})
	t.Run("leaves no temporary table", func(t *testing.T) {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE 'hub_auth_members_%' AND type='table'").Scan(&n); err != nil || n != 0 {
			t.Fatalf("leftover tables = %d, %v", n, err)
		}
	})
}

func TestSetMemberRole(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	owner, err := admitHubMember(ctx, db, "issuer", "owner", roleOwner)
	if err != nil {
		t.Fatal(err)
	}
	member, err := admitHubMember(ctx, db, "issuer", "bob", roleMember)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, issuer, id, from, to string
		wantErr                    bool
	}{
		{"promotes a member", "issuer", member, roleMember, roleAdmin, false},
		{"refuses a stale current role", "issuer", member, roleMember, roleAdmin, true},
		{"demotes an admin", "issuer", member, roleAdmin, roleMember, false},
		{"refuses another issuer", "other", member, roleMember, roleAdmin, true},
		{"never changes the owner", "issuer", owner, roleOwner, roleMember, true},
		{"never makes an owner", "issuer", member, roleMember, roleOwner, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := setMemberRole(ctx, db, tt.issuer, tt.id, tt.from, tt.to)
			if (err != nil) != tt.wantErr {
				t.Fatalf("setMemberRole error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
	var role string
	if err := db.QueryRow("SELECT role FROM hub_auth_members WHERE id=?", owner).Scan(&role); err != nil || role != roleOwner {
		t.Fatalf("owner role = %q, %v", role, err)
	}
}
