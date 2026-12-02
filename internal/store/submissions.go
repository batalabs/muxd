// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import "time"

type Submission struct {
	SessionID string
	Key       string
	Digest    string
	OwnerPID  int
	Epoch     string
	Status    string
	StartedAt string
}

func (s *Store) migrateSubmissions() error {
	_, err := s.db.Exec("CREATE TABLE IF NOT EXISTS session_submissions (" +
		"session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, key TEXT NOT NULL," +
		"digest TEXT NOT NULL, owner_pid INTEGER NOT NULL, status TEXT NOT NULL, started_at TEXT NOT NULL, epoch TEXT NOT NULL DEFAULT ''," +
		"PRIMARY KEY (session_id, key))")
	if err != nil {
		return err
	}
	return s.ensureExecutionEpoch("session_submissions")
}

func (s *Store) ClaimSubmission(sessionID, key, digest string, pid int, epoch string) (bool, error) {
	result, err := s.db.Exec("INSERT INTO session_submissions (session_id,key,digest,owner_pid,status,started_at,epoch) "+
		"VALUES (?,?,?,?,'accepted',?,?) ON CONFLICT (session_id,key) DO NOTHING",
		sessionID, key, digest, pid, time.Now().UTC().Format(time.RFC3339Nano), epoch)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) GetSubmission(sessionID, key string) (Submission, error) {
	var item Submission
	err := s.db.QueryRow("SELECT session_id,key,digest,owner_pid,status,started_at,epoch FROM session_submissions WHERE session_id=? AND key=?",
		sessionID, key).Scan(&item.SessionID, &item.Key, &item.Digest, &item.OwnerPID, &item.Status, &item.StartedAt, &item.Epoch)
	return item, err
}

func (s *Store) FinishSubmission(sessionID, key, status string) error {
	_, err := s.db.Exec("UPDATE session_submissions SET status = ? WHERE session_id = ? AND key = ? AND status = 'accepted'",
		status, sessionID, key)
	return err
}

// RunningTitles returns the titles of sessions with a turn that the process
// pid accepted and has not finished. A turn left behind by a process that
// stopped keeps its row, so the caller passes the live process to ask about.
func (s *Store) RunningTitles(pid int) ([]string, error) {
	rows, err := s.db.Query("SELECT s.title FROM session_submissions sub JOIN sessions s ON s.id = sub.session_id "+
		"WHERE sub.status = 'accepted' AND sub.owner_pid = ? ORDER BY sub.started_at", pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return nil, err
		}
		titles = append(titles, title)
	}
	return titles, rows.Err()
}
