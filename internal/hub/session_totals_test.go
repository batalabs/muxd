// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"testing"
)

func TestTotalSessions(t *testing.T) {
	counted := accountSessionRow{Stats: true, InputTokens: 1000, OutputTokens: 500, Cost: 0.25}
	offline := accountSessionRow{Stats: false}
	tests := []struct {
		name string
		rows []accountSessionRow
		want sessionTotals
	}{
		{"no sessions", nil, sessionTotals{}},
		{"sums the sessions with counts", []accountSessionRow{counted, counted}, sessionTotals{Cost: 0.5, Tokens: 3000}},
		{"leaves out rows without counts and says how many", []accountSessionRow{counted, offline, offline}, sessionTotals{Cost: 0.25, Tokens: 1500, Uncounted: 2}},
		{"only offline rows", []accountSessionRow{offline}, sessionTotals{Uncounted: 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := totalSessions(tc.rows); got != tc.want {
				t.Fatalf("totalSessions = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAdminSessionList_Totals(t *testing.T) {
	h := newTestHub(t)
	reported := []map[string]any{
		{"id": "a", "node_id": "n1", "node_name": "one", "input_tokens": float64(1200), "output_tokens": float64(300)},
		{"id": "b", "node_id": "n1", "node_name": "one", "input_tokens": float64(100), "output_tokens": float64(0)},
	}
	page := h.adminSessionList(context.Background(), reported)
	if page.Totals.Tokens != 1600 || page.Totals.Uncounted != 0 {
		t.Fatalf("totals = %+v, want 1600 tokens and none uncounted", page.Totals)
	}
}
