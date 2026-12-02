// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestUnassignedWorkerAndSessionRemoval(t *testing.T) {
	s := testStore(t)
	w := &domain.Worker{ID: "unassigned", Name: "Fixture worker", Role: "worker"}
	if err := s.CreateWorker(w); err != nil {
		t.Fatal(err)
	}
	session, err := s.CreateSession(t.TempDir(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateWorkerSessionID(w.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(session.ID); err != nil {
		t.Fatal(err)
	}
	created, err := s.GetWorker(w.ID)
	if err != nil || created.SessionID != "" {
		t.Fatalf("worker lost or kept a deleted session: %v", err)
	}
}

func TestMigratesLegacyWorkerWithActivity(t *testing.T) {
	for _, fixture := range []struct {
		name          string
		sessionColumn string
		channelColumn string
		channelConfig string
	}{
		{"existing channel config", "TEXT NOT NULL DEFAULT '' REFERENCES sessions(id) ON DELETE SET NULL",
			"channel_config TEXT NOT NULL DEFAULT '{\"fixture\":true}',", `{"fixture":true}`},
		{"legacy without channel config", "TEXT NOT NULL DEFAULT '' REFERENCES sessions(id) ON DELETE SET NULL", "", "{}"},
		{"nullable without channel config", "TEXT", "", "{}"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			testLegacyWorkerMigration(t, fixture.sessionColumn, fixture.channelColumn, fixture.channelConfig)
		})
	}
}

func testLegacyWorkerMigration(t *testing.T, sessionColumn, channelColumn, channelConfig string) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec("CREATE TABLE workers (" +
		"id TEXT PRIMARY KEY, name TEXT NOT NULL, role TEXT NOT NULL, persona TEXT NOT NULL DEFAULT ''," +
		"session_id " + sessionColumn + "," +
		"node_id TEXT NOT NULL DEFAULT '', triggers TEXT NOT NULL DEFAULT '[]', tool_scope TEXT NOT NULL DEFAULT '[]'," +
		"review_mode TEXT NOT NULL DEFAULT 'always', status TEXT NOT NULL DEFAULT 'idle'," +
		"webhook_secret TEXT NOT NULL DEFAULT '', " + channelColumn +
		"created_at TEXT NOT NULL DEFAULT (datetime('now')), updated_at TEXT NOT NULL DEFAULT (datetime('now')))")
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce legacy workers created while foreign-key checks were disabled.
	if _, err := db.Exec("PRAGMA foreign_keys=OFF; INSERT INTO workers (id,name,role) VALUES ('worker','legacy','worker');" +
		"CREATE TABLE messages (id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE," +
		"role TEXT NOT NULL, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (datetime('now')), sequence INTEGER NOT NULL);" +
		"INSERT INTO messages (id,session_id,role,content,sequence) VALUES ('orphan','missing','user','legacy message',1);" +
		"CREATE TABLE worker_activity (id TEXT PRIMARY KEY, worker_id TEXT NOT NULL REFERENCES workers(id) ON DELETE CASCADE," +
		"kind TEXT NOT NULL, content TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'pending', metadata TEXT NOT NULL DEFAULT '{}'," +
		"created_at TEXT NOT NULL DEFAULT (datetime('now')), updated_at TEXT NOT NULL DEFAULT (datetime('now')));" +
		"INSERT INTO worker_activity (id,worker_id,kind) VALUES ('event','worker','fixture'); PRAGMA foreign_keys=ON"); err != nil {
		t.Fatal(err)
	}
	s, err := NewFromDB(db)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.GetWorker("worker")
	if err != nil || worker.SessionID != "" || worker.Name != "legacy" {
		t.Fatalf("legacy worker lost during migration: %v", err)
	}
	if worker.ChannelConfig != channelConfig {
		t.Fatal("migration did not preserve or initialize the worker's channel configuration")
	}
	activity, err := s.GetWorkerActivity("event")
	if err != nil || activity.WorkerID != worker.ID {
		t.Fatalf("legacy activity lost during migration: %v", err)
	}
	var text string
	if err := db.QueryRow("SELECT content FROM messages WHERE id = 'orphan'").Scan(&text); err != nil || text != "legacy message" {
		t.Fatalf("migration did not preserve the existing orphaned message: %v", err)
	}
	if _, err := NewFromDB(db); err != nil {
		t.Fatalf("migration should be idempotent: %v", err)
	}
}
