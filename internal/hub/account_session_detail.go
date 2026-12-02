// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/batalabs/muxd/internal/domain"
)

const (
	// previewMessages is how many of the latest messages the detail shows.
	previewMessages = 6
	// previewChars caps each previewed message, in characters.
	previewChars = 300
	// maxWorkerTranscript caps the transcript read for a preview. Messages
	// are decoded one at a time, so only the kept ones stay in memory.
	maxWorkerTranscript = 64 << 20
)

// accountSessionDetail is the detail panel of a session list: the session
// row, whether its agent is working now, and a short text-only preview of
// its latest messages.
type accountSessionDetail struct {
	Session      accountSessionRow `json:"session"`
	Running      bool              `json:"running"`
	Preview      []previewMessage  `json:"preview"`
	PreviewError string            `json:"preview_error,omitempty"`
}

// previewMessage is one message of the preview: its role, when it was
// stored, and the start of its text. Tool calls, tool results, images and
// thinking are never included.
type previewMessage struct {
	Role      string    `json:"role"`
	At        time.Time `json:"at,omitzero"`
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated,omitempty"`
}

// workerMessage is a transcript message as the worker's messages route sends
// it. Workers before message times leave At zero.
type workerMessage struct {
	domain.TranscriptMessage
	At time.Time `json:"created_at"`
}

const previewOffline = "Preview unavailable while the worker is offline."

// memberSession resolves the {workerID}/{sessionID} path of a member route
// to one of the member's own sessions, whatever the member's role. It writes
// 404 for any other session and reports false.
func (h *Hub) memberSession(w http.ResponseWriter, r *http.Request, member hubDevice) (sessionSource, accountSessionRow, sessionModels, bool) {
	workerID, id := r.PathValue("workerID"), r.PathValue("sessionID")
	if !sessionIdentifier.MatchString(id) {
		http.NotFound(w, r)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	ok, err := permittedAccountWorker(r.Context(), h.db, member, workerID)
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	node := h.getNode(workerID)
	if !ok || node == nil {
		http.NotFound(w, r)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	models, err := h.sessionModels(r.Context())
	if err != nil {
		http.Error(w, "Session access unavailable", http.StatusServiceUnavailable)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	row, err := h.accountSessionRecord(r.Context(), member.memberID, node, id, models)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	if err != nil {
		http.Error(w, "Session access unavailable", http.StatusServiceUnavailable)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	return h.memberSessionSource(node, id), row, models, true
}

// accountSessionDetailPage answers GET /access/sessions/{workerID}/{sessionID}
// for the member's own session; any other session is 404.
func (h *Hub) accountSessionDetailPage(w http.ResponseWriter, r *http.Request, member hubDevice) {
	src, row, models, ok := h.memberSession(w, r, member)
	if !ok {
		return
	}
	writePageJSON(w, h.sessionDetail(r.Context(), src, row, models))
}

// sessionDetail adds the worker's counts, running state and message preview
// to a session row. An offline or silent worker leaves the row as it is and
// says why there is no preview.
func (h *Hub) sessionDetail(ctx context.Context, src sessionSource, row accountSessionRow, models sessionModels) accountSessionDetail {
	detail := accountSessionDetail{Session: row, Preview: []previewMessage{}}
	if !row.WorkerOnline {
		detail.PreviewError = previewOffline
		return detail
	}
	ctx, cancel := context.WithTimeout(ctx, 2*accountStatsTimeout)
	defer cancel()
	if !row.Stats {
		if sess, err := h.workerSession(ctx, src); err == nil {
			applySessionStats(&detail.Session, sess, models)
		}
	}
	detail.Running = h.workerRunning(ctx, src)
	preview, err := h.workerPreview(ctx, src)
	if err != nil {
		h.logf("session preview: worker %s: %v", src.node.ID, err)
		detail.PreviewError = "Preview unavailable: the worker did not answer."
		return detail
	}
	detail.Preview = preview
	return detail
}

// accountSessionRecord reads one of the member's sessions from the Hub's
// records. It returns sql.ErrNoRows for a session the member does not own.
func (h *Hub) accountSessionRecord(ctx context.Context, memberID string, node *Node, id string, models sessionModels) (accountSessionRow, error) {
	row := accountSessionRow{ID: id, WorkerID: node.ID, WorkerName: node.Name, WorkerOnline: placementOnline(node)}
	var created, updated int64
	err := h.db.QueryRowContext(ctx, `SELECT workspace,model,title,created_at,updated_at FROM hub_auth_sessions
 WHERE worker_id=? AND id=? AND member_id=?`, node.ID, id, memberID).Scan(&row.Workspace, &row.Model, &row.Title, &created, &updated)
	if err != nil {
		return row, err
	}
	row.ModelLabel = models.label(row.Model)
	row.CreatedAt, row.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return row, nil
}

// errWorkerNoSession is a worker's 404 for a session it does not have.
var errWorkerNoSession = errors.New("the worker has no such session")

// workerSession reads one session's counts from its worker.
func (h *Hub) workerSession(ctx context.Context, src sessionSource) (domain.Session, error) {
	var sess domain.Session
	resp, err := h.sessionGet(ctx, src, "", sessionRequestTimeout)
	if err != nil {
		return sess, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return sess, errWorkerNoSession
	}
	if resp.StatusCode != http.StatusOK {
		return sess, fmt.Errorf("worker answered %d", resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&sess)
	if err == nil && sess.ID != src.id {
		err = errors.New("worker returned a different session")
	}
	return sess, err
}

// workerRunning reports whether the session's agent is working now. A worker
// that does not say counts as idle.
func (h *Hub) workerRunning(ctx context.Context, src sessionSource) bool {
	resp, err := h.sessionGet(ctx, src, "/status", sessionRequestTimeout)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var status struct {
		Running bool `json:"agent_running"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&status) != nil {
		return false
	}
	return status.Running
}

// workerPreview reads a session's transcript from its worker and keeps the
// text of the latest messages.
func (h *Hub) workerPreview(ctx context.Context, src sessionSource) ([]previewMessage, error) {
	resp, err := h.sessionGet(ctx, src, "/messages", sessionRequestTimeout)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("worker answered %d", resp.StatusCode)
	}
	return transcriptPreview(io.LimitReader(resp.Body, maxWorkerTranscript))
}

// transcriptPreview decodes a JSON array of transcript messages and returns
// the last previewMessages that carry text, each cut to previewChars.
func transcriptPreview(body io.Reader) ([]previewMessage, error) {
	kept := make([]previewMessage, 0, previewMessages)
	err := eachWorkerMessage(body, func(msg workerMessage) {
		preview, ok := previewOf(msg.TranscriptMessage)
		if !ok {
			return
		}
		preview.At = msg.At
		if len(kept) == previewMessages {
			kept = append(kept[:0], kept[1:]...)
		}
		kept = append(kept, preview)
	})
	if err != nil {
		return nil, err
	}
	return kept, nil
}

// eachWorkerMessage decodes a JSON array of transcript messages one at a
// time. A session with no messages yet is answered with null.
func eachWorkerMessage(body io.Reader, visit func(workerMessage)) error {
	dec := json.NewDecoder(body)
	tok, err := dec.Token()
	if err == nil && tok == nil {
		return nil
	}
	if err != nil || tok != json.Delim('[') {
		return errors.New("transcript is not a list")
	}
	for dec.More() {
		var msg workerMessage
		if err := dec.Decode(&msg); err != nil {
			return fmt.Errorf("decoding transcript: %w", err)
		}
		visit(msg)
	}
	return nil
}

// previewOf returns a message's role and text; ok is false for messages with
// no text, such as a tool result.
func previewOf(msg domain.TranscriptMessage) (previewMessage, bool) {
	if msg.Role != "user" && msg.Role != "assistant" {
		return previewMessage{}, false
	}
	text := strings.TrimSpace(msg.TextContent())
	if text == "" {
		return previewMessage{}, false
	}
	preview := previewMessage{Role: msg.Role, Text: text}
	if utf8.RuneCountInString(text) > previewChars {
		preview.Text = strings.TrimSpace(string([]rune(text)[:previewChars])) + "…"
		preview.Truncated = true
	}
	return preview, true
}
