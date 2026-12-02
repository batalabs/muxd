// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/batalabs/muxd/internal/config"
)

// TestHub_Settings_concurrentAccess must run under -race: settings writes and
// reads share h.prefs with the dashboard settings page.
func TestHub_Settings_concurrentAccess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	h := newTestHub(t)
	h.prefs = &config.Preferences{}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			body, _ := json.Marshal(ChannelSettings{SlackBotToken: "xoxb-token-" + string(rune('a'+i))})
			w := httptest.NewRecorder()
			h.handleUpdateSettings(w, httptest.NewRequest("PUT", "/api/hub/settings", bytes.NewReader(body)))
			if w.Code != http.StatusOK {
				t.Errorf("PUT settings: expected 200, got %d: %s", w.Code, w.Body.String())
			}
		}()
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			h.handleGetSettings(w, httptest.NewRequest("GET", "/api/hub/settings", nil))
			if w.Code != http.StatusOK {
				t.Errorf("GET settings: expected 200, got %d", w.Code)
			}
		}()
	}
	wg.Wait()
}
