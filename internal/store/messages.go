// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// AppendMessage stores a plain-text message for a session.
func (s *Store) AppendMessage(sessionID, role, content string, tokens int) error {
	return s.appendMessage(sessionID, role, content, "text", tokens)
}

// AppendMessageBlocks stores a message with structured content blocks for a session.
func (s *Store) AppendMessageBlocks(sessionID, role string, blocks []domain.ContentBlock, tokens int) error {
	blocksJSON, err := json.Marshal(blocks)
	if err != nil {
		return fmt.Errorf("marshaling blocks: %w", err)
	}
	return s.appendMessage(sessionID, role, string(blocksJSON), "blocks", tokens)
}

// appendMessage assigns the next sequence number and inserts the message in
// one transaction so concurrent appends cannot reuse a sequence.
func (s *Store) appendMessage(sessionID, role, content, contentType string, tokens int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin append message: %w", err)
	}
	defer tx.Rollback()

	var seq int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(sequence), 0) + 1 FROM messages WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return fmt.Errorf("next message sequence: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO messages (id, session_id, role, content, content_type, tokens, sequence)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		domain.NewUUID(), sessionID, role, content, contentType, tokens, seq); err != nil {
		return fmt.Errorf("insert message: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE sessions SET message_count = ?, updated_at = datetime('now') WHERE id = ?`,
		seq, sessionID); err != nil {
		return fmt.Errorf("update message count: %w", err)
	}
	return tx.Commit()
}

// GetMessages returns all messages for a session, ordered by sequence.
func (s *Store) GetMessages(sessionID string) ([]domain.TranscriptMessage, error) {
	rows, err := s.db.Query(
		`SELECT role, content, COALESCE(content_type, 'text'), created_at FROM messages WHERE session_id = ? ORDER BY sequence`,
		sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTranscriptMessages(rows)
}

// scanTranscriptMessages reads (role, content, content_type, created_at)
// rows. Block messages expose their text blocks joined as Content.
func scanTranscriptMessages(rows *sql.Rows) ([]domain.TranscriptMessage, error) {
	var msgs []domain.TranscriptMessage
	for rows.Next() {
		var m domain.TranscriptMessage
		var contentType, created string
		if err := rows.Scan(&m.Role, &m.Content, &contentType, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = parseStoredTime(created)
		if contentType == "blocks" {
			var blocks []domain.ContentBlock
			if err := json.Unmarshal([]byte(m.Content), &blocks); err == nil {
				m.Blocks = blocks
				var texts []string
				for _, b := range blocks {
					if b.Type == "text" {
						texts = append(texts, b.Text)
					}
				}
				m.Content = strings.Join(texts, "\n")
			}
		}
		msgs = append(msgs, m)
	}
	return msgs, rows.Err()
}

// parseStoredTime reads a time SQLite's datetime('now') wrote, which is UTC
// without a zone. An unreadable time is zero.
func parseStoredTime(s string) time.Time {
	for _, layout := range []string{time.DateTime, time.RFC3339Nano} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// SaveCompaction persists a compaction record for a session.
// summaryFormat is "json" for structured summaries or "text" for legacy prose.
func (s *Store) SaveCompaction(sessionID, summaryText, summaryFormat string, cutoffSequence int) error {
	_, err := s.db.Exec(
		`INSERT INTO compactions (id, session_id, summary_text, summary_format, cutoff_sequence)
		 VALUES (?, ?, ?, ?, ?)`,
		domain.NewUUID(), sessionID, summaryText, summaryFormat, cutoffSequence)
	return err
}

// LatestCompaction returns the most recent compaction for a session.
// Returns sql.ErrNoRows if no compaction exists.
func (s *Store) LatestCompaction(sessionID string) (summaryText, summaryFormat string, cutoffSequence int, err error) {
	err = s.db.QueryRow(
		`SELECT summary_text, COALESCE(summary_format, 'text'), cutoff_sequence FROM compactions
		 WHERE session_id = ? ORDER BY rowid DESC LIMIT 1`, sessionID).
		Scan(&summaryText, &summaryFormat, &cutoffSequence)
	return
}

// GetMessagesAfterSequence returns messages with sequence > afterSequence, ordered by sequence.
func (s *Store) GetMessagesAfterSequence(sessionID string, afterSequence int) ([]domain.TranscriptMessage, error) {
	rows, err := s.db.Query(
		`SELECT role, content, COALESCE(content_type, 'text'), created_at FROM messages
		 WHERE session_id = ? AND sequence > ? ORDER BY sequence`,
		sessionID, afterSequence)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTranscriptMessages(rows)
}

// MessageMaxSequence returns the highest message sequence number for a session, or 0 if none.
func (s *Store) MessageMaxSequence(sessionID string) (int, error) {
	var seq int
	err := s.db.QueryRow(
		`SELECT COALESCE(MAX(sequence), 0) FROM messages WHERE session_id = ?`, sessionID).
		Scan(&seq)
	return seq, err
}
