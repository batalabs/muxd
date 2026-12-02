// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

func (s *Store) migrate() error {
	// Create tables (IF NOT EXISTS so we don't overwrite).
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			project_path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT 'New Session',
			model TEXT NOT NULL DEFAULT '',
			total_tokens INTEGER DEFAULT 0,
			message_count INTEGER DEFAULT 0,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS messages (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			tokens INTEGER DEFAULT 0,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			sequence INTEGER NOT NULL
		);
	`); err != nil {
		return err
	}

	// Add missing columns to existing DBs before creating indexes.
	// Ignore errors (column already exists).
	for _, q := range []string{
		`ALTER TABLE sessions ADD COLUMN project_path TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sessions ADD COLUMN model TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sessions ADD COLUMN total_tokens INTEGER DEFAULT 0`,
		`ALTER TABLE sessions ADD COLUMN message_count INTEGER DEFAULT 0`,
		`ALTER TABLE messages ADD COLUMN content TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE messages ADD COLUMN tokens INTEGER DEFAULT 0`,
		`ALTER TABLE messages ADD COLUMN content_type TEXT NOT NULL DEFAULT 'text'`,
		`ALTER TABLE sessions ADD COLUMN input_tokens INTEGER DEFAULT 0`,
		`ALTER TABLE sessions ADD COLUMN output_tokens INTEGER DEFAULT 0`,
		`ALTER TABLE sessions ADD COLUMN parent_session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sessions ADD COLUMN branch_point INTEGER DEFAULT 0`,
		`ALTER TABLE sessions ADD COLUMN tags TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sessions ADD COLUMN starred INTEGER NOT NULL DEFAULT 0`,
	} {
		// ALTER TABLE errors expected -column may already exist.
		_, _ = s.db.Exec(q)
	}

	// Migrate from old 'message_text' column to 'content', then drop the old column.
	// This handles databases created with an older schema.
	_, _ = s.db.Exec(`UPDATE messages SET content = message_text WHERE content = '' AND message_text IS NOT NULL AND message_text != ''`)
	_, _ = s.db.Exec(`ALTER TABLE messages DROP COLUMN message_text`)

	// Compactions table for persistent compaction state.
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS compactions (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
			summary_text TEXT NOT NULL,
			cutoff_sequence INTEGER NOT NULL,
			created_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
	`); err != nil {
		return err
	}
	// Add missing columns to compactions (errors ignored — column may already exist).
	_, _ = s.db.Exec(`ALTER TABLE compactions ADD COLUMN summary_format TEXT NOT NULL DEFAULT 'text'`)

	// Scheduled tool-call jobs.
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS scheduled_tool_jobs (
			id TEXT PRIMARY KEY,
			tool_name TEXT NOT NULL,
			tool_input_json TEXT NOT NULL,
			scheduled_for TEXT NOT NULL,
			recurrence TEXT NOT NULL DEFAULT 'once',
			status TEXT NOT NULL DEFAULT 'pending',
			attempt_count INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			last_result TEXT NOT NULL DEFAULT '',
			last_attempt_at TEXT,
			completed_at TEXT,
			created_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
	`); err != nil {
		return err
	}

	// Workers and worker activity tables.
	if _, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS workers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			role TEXT NOT NULL,
			persona TEXT NOT NULL DEFAULT '',
			session_id TEXT,
			node_id TEXT NOT NULL DEFAULT '',
			triggers TEXT NOT NULL DEFAULT '[]',
			tool_scope TEXT NOT NULL DEFAULT '[]',
			review_mode TEXT NOT NULL DEFAULT 'always',
			status TEXT NOT NULL DEFAULT 'idle',
			webhook_secret TEXT NOT NULL DEFAULT '',
			channel_config TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS worker_activity (
			id TEXT PRIMARY KEY,
			worker_id TEXT NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			metadata TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
	`); err != nil {
		return err
	}

	if err := s.ensureWorkerColumns(); err != nil {
		return err
	}
	if err := s.ensureExecutionEpoch("scheduled_tool_jobs"); err != nil {
		return err
	}
	if err := s.migrateLocalRuns(); err != nil {
		return err
	}
	if err := s.migrateSubmissions(); err != nil {
		return err
	}

	// Create indexes (after columns exist).
	_, err := s.db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(project_path);
		CREATE INDEX IF NOT EXISTS idx_sessions_updated ON sessions(updated_at DESC);
		CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id, sequence);
		CREATE INDEX IF NOT EXISTS idx_compactions_session ON compactions(session_id);
		CREATE INDEX IF NOT EXISTS idx_scheduled_tool_jobs_due ON scheduled_tool_jobs(status, scheduled_for);
		CREATE INDEX IF NOT EXISTS idx_worker_activity_worker ON worker_activity(worker_id, created_at DESC);
		CREATE INDEX IF NOT EXISTS idx_workers_session ON workers(session_id);
	`)
	if err != nil {
		return err
	}

	return s.migrateWorkerSessionNullability()
}
