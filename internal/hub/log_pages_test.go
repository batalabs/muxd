// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/store"
)

func TestHandleWebLogs(t *testing.T) {
	h := newTestHub(t)
	h.SetStore(store.NewStoreWithDB(h.db))
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	if _, err := h.db.Exec(`INSERT INTO hub_logs (id, node_id, level, message, created_at) VALUES
		('a', 'n1', 'warn', 'heartbeat <late>', '2026-11-28T09:05:07Z')`); err != nil {
		t.Fatalf("insert log: %v", err)
	}
	get := func(t *testing.T, path string, accept string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: "hub_token", Value: h.token})
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", path, w.Code)
		}
		return w.Body.String()
	}

	t.Run("JSON carries the UTC clock text and an RFC 3339 time", func(t *testing.T) {
		var page struct {
			Logs []logLine
		}
		if err := json.Unmarshal([]byte(get(t, "/logs", "application/json")), &page); err != nil {
			t.Fatalf("decode logs JSON: %v", err)
		}
		if len(page.Logs) != 1 || page.Logs[0].At != "2026-11-28T09:05:07Z" || page.Logs[0].Time != "Nov 28 09:05:07" {
			t.Fatalf("unexpected log lines %+v", page.Logs)
		}
	})

	for _, tc := range []struct {
		name, path string
		want       []string
		absent     []string
	}{
		{
			name:   "partial renders escaped lines with lowercase levels",
			path:   "/logs?partial=1",
			want:   []string{`<li class="log-line">`, `log-level log-level-warn">warn<`, `heartbeat &lt;late&gt;`},
			absent: []string{"style=", "WARN"},
		},
		{
			name: "partial without matches renders the empty row",
			path: "/logs?partial=1&level=error",
			want: []string{`<li class="empty">No log lines match.</li>`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := get(t, tc.path, "")
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %q:\n%s", want, body)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(body, absent) {
					t.Errorf("body should not contain %q:\n%s", absent, body)
				}
			}
		})
	}
}

func TestHub_handleLogStream_endsOnShutdown(t *testing.T) {
	h := newTestHub(t)
	// The request context is never cancelled, like a browser that keeps the
	// stream open while the Hub shuts down.
	req := httptest.NewRequest(http.MethodGet, "/logs/live", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.handleLogStream(httptest.NewRecorder(), req)
	}()
	close(h.done)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("log stream kept running after the Hub shut down")
	}
}
