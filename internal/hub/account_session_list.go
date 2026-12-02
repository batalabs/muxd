// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

const (
	// maxAccountSessions caps the sessions Your sessions lists.
	maxAccountSessions = 300
	// accountStatsTimeout bounds how long the page waits for a worker's
	// token counts; a slow worker's sessions show without them.
	accountStatsTimeout = 3 * time.Second
	// maxWorkerSessionList caps the worker's session list read for stats.
	maxWorkerSessionList = 8 << 20
)

// accountSessionRow is one of the member's sessions on Your sessions: the
// Hub's record, plus the counts its worker reports when it is reachable.
type accountSessionRow struct {
	ID           string    `json:"id"`
	WorkerID     string    `json:"worker_id"`
	WorkerName   string    `json:"worker_name"`
	WorkerOnline bool      `json:"worker_online"`
	Workspace    string    `json:"workspace"`
	Model        string    `json:"model"`
	ModelLabel   string    `json:"model_label"`
	Title        string    `json:"title"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	// Stats reports whether the worker answered with the counts below.
	Stats        bool    `json:"stats"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	MessageCount int     `json:"message_count"`
	Cost         float64 `json:"cost"`
	// Member names who started the session, on the Hub's Sessions page. It
	// is empty there for a session the Hub has no record of, such as one
	// started in a terminal on the worker's own machine.
	Member string `json:"member,omitempty"`
}

// sessionModels resolves a session's model id to the label people know and
// the model id prices are listed under. Hosted models ("hub:<id>") use the
// Hub's label and upstream model.
type sessionModels map[string]hostedModel

func (h *Hub) sessionModels(ctx context.Context) (sessionModels, error) {
	models, err := h.hostedModels(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(sessionModels, len(models))
	for _, model := range models {
		byID[model.ID] = model
	}
	return byID, nil
}

func (m sessionModels) label(model string) string {
	id, hosted := provider.HostedModelID(model)
	if !hosted {
		return model
	}
	if known, ok := m[id]; ok && known.Label != "" {
		return known.Label
	}
	return id
}

func (m sessionModels) cost(model string, input, output int) float64 {
	if id, hosted := provider.HostedModelID(model); hosted {
		model = m[id].Upstream
	}
	return provider.ModelCost(model, input, output)
}

// listAccountSessions returns the member's own sessions on the given workers,
// newest activity first. Only hub_auth_sessions rows with the member's id are
// read, whatever the member's role.
func (h *Hub) listAccountSessions(ctx context.Context, memberID string, nodes []*Node, models sessionModels) ([]accountSessionRow, error) {
	rows := make([]accountSessionRow, 0)
	if len(nodes) == 0 {
		return rows, nil
	}
	byID := make(map[string]*Node, len(nodes))
	args := []any{memberID}
	for _, node := range nodes {
		byID[node.ID] = node
		args = append(args, node.ID)
	}
	args = append(args, maxAccountSessions)
	query := fmt.Sprintf(`SELECT worker_id,id,workspace,model,title,created_at,updated_at FROM hub_auth_sessions
 WHERE member_id = ? AND worker_id IN (%s) ORDER BY updated_at DESC,id LIMIT ?`, strings.TrimSuffix(strings.Repeat("?,", len(nodes)), ","))
	result, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer result.Close()
	for result.Next() {
		var row accountSessionRow
		var created, updated int64
		if err := result.Scan(&row.WorkerID, &row.ID, &row.Workspace, &row.Model, &row.Title, &created, &updated); err != nil {
			return nil, err
		}
		node := byID[row.WorkerID]
		row.WorkerName, row.WorkerOnline = node.Name, placementOnline(node)
		row.ModelLabel = models.label(row.Model)
		row.CreatedAt, row.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		rows = append(rows, row)
	}
	if err := result.Err(); err != nil {
		return nil, err
	}
	h.enrichAccountSessions(ctx, rows, byID, models)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].UpdatedAt.After(rows[j].UpdatedAt) })
	return rows, nil
}

// enrichAccountSessions adds each online worker's counts to the rows, asking
// the workers in parallel. A worker that fails or is slow leaves its rows
// without stats.
func (h *Hub) enrichAccountSessions(ctx context.Context, rows []accountSessionRow, nodes map[string]*Node, models sessionModels) {
	wanted := make(map[string]bool)
	for _, row := range rows {
		if row.WorkerOnline {
			wanted[row.WorkerID] = true
		}
	}
	ctx, cancel := context.WithTimeout(ctx, accountStatsTimeout)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	reported := make(map[string]map[string]domain.Session, len(wanted))
	for id := range wanted {
		node := nodes[id]
		wg.Go(func() {
			sessions, err := h.workerSessionList(ctx, node)
			if err != nil {
				h.logf("session stats: worker %s: %v", node.ID, err)
				return
			}
			mu.Lock()
			reported[node.ID] = sessions
			mu.Unlock()
		})
	}
	wg.Wait()
	for i := range rows {
		if sess, ok := reported[rows[i].WorkerID][rows[i].ID]; ok {
			applySessionStats(&rows[i], sess, models)
		}
	}
}

// applySessionStats copies a worker's counts onto a row. The worker's last
// update counts as activity, as does a title it chose.
func applySessionStats(row *accountSessionRow, sess domain.Session, models sessionModels) {
	row.Stats = true
	row.InputTokens, row.OutputTokens, row.MessageCount = sess.InputTokens, sess.OutputTokens, sess.MessageCount
	row.Cost = models.cost(row.Model, sess.InputTokens, sess.OutputTokens)
	if sess.UpdatedAt.After(row.UpdatedAt) {
		row.UpdatedAt = sess.UpdatedAt.UTC()
	}
	if row.Title == "" {
		row.Title = sess.Title
	}
}

// workerSessionList reads a worker's recent sessions, keyed by id.
func (h *Hub) workerSessionList(ctx context.Context, node *Node) (map[string]domain.Session, error) {
	resp, err := h.accountWorkerRequest(ctx, node, http.MethodGet, "/api/sessions?limit=500", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("worker answered %d", resp.StatusCode)
	}
	var sessions []domain.Session
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxWorkerSessionList)).Decode(&sessions); err != nil {
		return nil, fmt.Errorf("decoding session list: %w", err)
	}
	byID := make(map[string]domain.Session, len(sessions))
	for _, sess := range sessions {
		byID[sess.ID] = sess
	}
	return byID, nil
}

// placementOnline reports whether a worker can take requests from Your
// sessions: online and with a reported workspace.
func placementOnline(node *Node) bool {
	return node.Status == StatusOnline && node.Workspace != ""
}
