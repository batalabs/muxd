// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// testStore returns a Store backed by an in-memory SQLite database.
func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatalf("open in-memory db: %v", err)
	}
	s, err := NewFromDB(db)
	if err != nil {
		db.Close()
		t.Fatalf("new store from db: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestStore_migrate_idempotent(t *testing.T) {
	s := testStore(t)

	t.Run("running migrate twice does not error", func(t *testing.T) {
		if err := s.migrate(); err != nil {
			t.Fatalf("second migrate: %v", err)
		}
	})
}
