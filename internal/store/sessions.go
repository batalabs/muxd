// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// CreateSession inserts a new session with the given project path and model.
func (s *Store) CreateSession(projectPath, model string) (*domain.Session, error) {
	sess := &domain.Session{
		ID:          domain.NewUUID(),
		ProjectPath: projectPath,
		Title:       "New Session",
		Model:       model,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	_, err := s.db.Exec(
		`INSERT INTO sessions (id, project_path, title, model, created_at, updated_at)
		 VALUES (?, ?, ?, ?, datetime(?), datetime(?))`,
		sess.ID, sess.ProjectPath, sess.Title, sess.Model,
		sess.CreatedAt.UTC().Format(time.RFC3339),
		sess.UpdatedAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// GetSession retrieves a session by its full ID.
func (s *Store) GetSession(id string) (*domain.Session, error) {
	row := s.db.QueryRow(
		`SELECT id, project_path, title, model, total_tokens, COALESCE(input_tokens,0), COALESCE(output_tokens,0), message_count, COALESCE(parent_session_id,''), COALESCE(branch_point,0), COALESCE(tags,''), COALESCE(starred,0), created_at, updated_at
		 FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

// LatestSession returns the most recently updated session for a project path.
func (s *Store) LatestSession(projectPath string) (*domain.Session, error) {
	row := s.db.QueryRow(
		`SELECT id, project_path, title, model, total_tokens, COALESCE(input_tokens,0), COALESCE(output_tokens,0), message_count, COALESCE(parent_session_id,''), COALESCE(branch_point,0), COALESCE(tags,''), COALESCE(starred,0), created_at, updated_at
		 FROM sessions WHERE project_path = ? ORDER BY updated_at DESC LIMIT 1`, projectPath)
	return scanSession(row)
}

// ListSessions returns the most recent sessions up to limit.
// If projectPath is non-empty, results are filtered to that project.
// If projectPath is empty, all sessions are returned.
func (s *Store) ListSessions(projectPath string, limit int) ([]domain.Session, error) {
	if limit <= 0 {
		limit = 10
	}
	var rows *sql.Rows
	var err error
	if projectPath == "" {
		rows, err = s.db.Query(
			`SELECT id, project_path, title, model, total_tokens, COALESCE(input_tokens,0), COALESCE(output_tokens,0), message_count, COALESCE(parent_session_id,''), COALESCE(branch_point,0), COALESCE(tags,''), COALESCE(starred,0), created_at, updated_at
			 FROM sessions ORDER BY updated_at DESC LIMIT ?`,
			limit)
	} else {
		rows, err = s.db.Query(
			`SELECT id, project_path, title, model, total_tokens, COALESCE(input_tokens,0), COALESCE(output_tokens,0), message_count, COALESCE(parent_session_id,''), COALESCE(branch_point,0), COALESCE(tags,''), COALESCE(starred,0), created_at, updated_at
			 FROM sessions WHERE project_path = ? ORDER BY updated_at DESC LIMIT ?`,
			projectPath, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []domain.Session
	for rows.Next() {
		var sess domain.Session
		var createdStr, updatedStr string
		var starredInt int
		if err := rows.Scan(&sess.ID, &sess.ProjectPath, &sess.Title, &sess.Model,
			&sess.TotalTokens, &sess.InputTokens, &sess.OutputTokens,
			&sess.MessageCount, &sess.ParentSessionID, &sess.BranchPoint,
			&sess.Tags, &starredInt, &createdStr, &updatedStr); err != nil {
			return nil, err
		}
		sess.Starred = starredInt != 0
		if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
			sess.CreatedAt = t
		}
		if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
			sess.UpdatedAt = t
		}
		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}

// DeleteSession removes a session and its messages (via ON DELETE CASCADE).
func (s *Store) DeleteSession(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE workers SET session_id = NULL WHERE session_id = ? AND EXISTS (SELECT 1 FROM sessions WHERE id = ?)", id, id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM sessions WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateSessionTitle sets the title of a session.
func (s *Store) UpdateSessionTitle(id, title string) error {
	_, err := s.db.Exec(
		`UPDATE sessions SET title = ?, updated_at = datetime('now') WHERE id = ?`,
		title, id)
	return err
}

// UpdateSessionTokens sets the token counts for a session.
func (s *Store) UpdateSessionTokens(id string, inputTokens, outputTokens int) error {
	totalTokens := inputTokens + outputTokens
	_, err := s.db.Exec(
		`UPDATE sessions SET total_tokens = ?, input_tokens = ?, output_tokens = ?, updated_at = datetime('now') WHERE id = ?`,
		totalTokens, inputTokens, outputTokens, id)
	return err
}

// UpdateSessionModel sets the model for a session.
func (s *Store) UpdateSessionModel(id, model string) error {
	_, err := s.db.Exec(
		`UPDATE sessions SET model = ?, updated_at = datetime('now') WHERE id = ?`,
		model, id)
	return err
}

// UpdateSessionTags sets the tags for a session.
func (s *Store) UpdateSessionTags(id, tags string) error {
	_, err := s.db.Exec(
		`UPDATE sessions SET tags = ?, updated_at = datetime('now') WHERE id = ?`,
		tags, id)
	return err
}

// ToggleSessionStar toggles the starred state of a session.
// Returns the new starred state.
func (s *Store) ToggleSessionStar(id string) (bool, error) {
	// A single statement keeps concurrent toggles from reading the same state.
	var starred int
	err := s.db.QueryRow(
		`UPDATE sessions SET starred = CASE WHEN COALESCE(starred, 0) = 0 THEN 1 ELSE 0 END, updated_at = datetime('now')
		 WHERE id = ? RETURNING starred`, id).Scan(&starred)
	if err != nil {
		return false, err
	}
	return starred != 0, nil
}

// SetSessionStar sets the starred state of a session to the specified value.
func (s *Store) SetSessionStar(id string, starred bool) error {
	starredInt := 0
	if starred {
		starredInt = 1
	}
	_, err := s.db.Exec(
		`UPDATE sessions SET starred = ?, updated_at = datetime('now') WHERE id = ?`,
		starredInt, id)
	return err
}

// ListStarredSessions returns all starred sessions.
func (s *Store) ListStarredSessions(limit int) ([]domain.Session, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(
		`SELECT id, project_path, title, model, total_tokens, COALESCE(input_tokens,0), COALESCE(output_tokens,0), message_count, COALESCE(parent_session_id,''), COALESCE(branch_point,0), COALESCE(tags,''), COALESCE(starred,0), created_at, updated_at
		 FROM sessions WHERE starred = 1 ORDER BY updated_at DESC LIMIT ?`,
		limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []domain.Session
	for rows.Next() {
		var sess domain.Session
		var createdStr, updatedStr string
		var starredInt int
		err := rows.Scan(&sess.ID, &sess.ProjectPath, &sess.Title, &sess.Model,
			&sess.TotalTokens, &sess.InputTokens, &sess.OutputTokens,
			&sess.MessageCount, &sess.ParentSessionID, &sess.BranchPoint,
			&sess.Tags, &starredInt, &createdStr, &updatedStr)
		if err != nil {
			return nil, err
		}
		sess.Starred = starredInt != 0
		if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
			sess.CreatedAt = t
		}
		if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
			sess.UpdatedAt = t
		}
		sessions = append(sessions, sess)
	}
	if sessions == nil {
		sessions = []domain.Session{}
	}
	return sessions, rows.Err()
}

// TouchSession updates the session's updated_at timestamp.
func (s *Store) TouchSession(id string) error {
	_, err := s.db.Exec(
		`UPDATE sessions SET updated_at = datetime('now') WHERE id = ?`, id)
	return err
}

// BranchSession creates a new session forked from fromSessionID, copying
// messages up to atSequence. If atSequence <= 0, all messages are copied.
func (s *Store) BranchSession(fromSessionID string, atSequence int) (*domain.Session, error) {
	src, err := s.GetSession(fromSessionID)
	if err != nil {
		return nil, fmt.Errorf("source session: %w", err)
	}

	if atSequence <= 0 {
		maxSeq, seqErr := s.MessageMaxSequence(fromSessionID)
		if seqErr != nil {
			return nil, fmt.Errorf("max sequence: %w", seqErr)
		}
		atSequence = maxSeq
	}

	newID := domain.NewUUID()
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	// Insert new session with parent reference.
	_, err = tx.Exec(
		`INSERT INTO sessions (id, project_path, title, model, total_tokens, input_tokens, output_tokens, message_count, parent_session_id, branch_point, tags, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, datetime(?), datetime(?))`,
		newID, src.ProjectPath, src.Title+" (branch)", src.Model,
		0, 0, 0,
		fromSessionID, atSequence, src.Tags,
		now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("insert session: %w", err)
	}

	// Copy messages up to atSequence with new UUIDs and renumbered sequence.
	rows, err := tx.Query(
		`SELECT role, content, COALESCE(content_type, 'text'), tokens, sequence FROM messages
		 WHERE session_id = ? AND sequence <= ? ORDER BY sequence`,
		fromSessionID, atSequence)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}

	var count int
	for rows.Next() {
		var role, content, contentType string
		var tokens, seq int
		if err := rows.Scan(&role, &content, &contentType, &tokens, &seq); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan message: %w", err)
		}
		count++
		_, err = tx.Exec(
			`INSERT INTO messages (id, session_id, role, content, content_type, tokens, sequence)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			domain.NewUUID(), newID, role, content, contentType, tokens, seq)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("copy message: %w", err)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}

	// Update the message count on the new session.
	_, err = tx.Exec(`UPDATE sessions SET message_count = ? WHERE id = ?`, count, newID)
	if err != nil {
		return nil, fmt.Errorf("update message_count: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return s.GetSession(newID)
}

// SessionTitle returns the title for a session, or "Unknown" if not found.
func (s *Store) SessionTitle(id string) string {
	var title string
	err := s.db.QueryRow(`SELECT title FROM sessions WHERE id = ?`, id).Scan(&title)
	if err != nil {
		return "Unknown"
	}
	return title
}

// FindSessionByPrefix matches a session by ID prefix (at least 4 chars).
func (s *Store) FindSessionByPrefix(prefix string) (*domain.Session, error) {
	row := s.db.QueryRow(
		`SELECT id, project_path, title, model, total_tokens, COALESCE(input_tokens,0), COALESCE(output_tokens,0), message_count, COALESCE(parent_session_id,''), COALESCE(branch_point,0), COALESCE(tags,''), COALESCE(starred,0), created_at, updated_at
		 FROM sessions WHERE id LIKE ? || '%' ORDER BY updated_at DESC LIMIT 1`, prefix)
	return scanSession(row)
}

func scanSession(row *sql.Row) (*domain.Session, error) {
	var sess domain.Session
	var createdStr, updatedStr string
	var starredInt int
	err := row.Scan(&sess.ID, &sess.ProjectPath, &sess.Title, &sess.Model,
		&sess.TotalTokens, &sess.InputTokens, &sess.OutputTokens,
		&sess.MessageCount, &sess.ParentSessionID, &sess.BranchPoint,
		&sess.Tags, &starredInt, &createdStr, &updatedStr)
	if err != nil {
		return nil, err
	}
	sess.Starred = starredInt != 0
	if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
		sess.CreatedAt = t
	}
	if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
		sess.UpdatedAt = t
	}
	return &sess, nil
}
