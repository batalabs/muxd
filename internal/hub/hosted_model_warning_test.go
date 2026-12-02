// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHostedModelDone_WarningApartFromNotice(t *testing.T) {
	f := newPasswordHub(t)
	tests := []struct {
		name, warning string
	}{
		{"a clean save has no warning", ""},
		{"an unchecked key comes back as a warning", "The Hub could not reach the provider to check the key; it was saved anyway."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/access/models", nil)
			r.Header.Set("Accept", "application/json")
			w := httptest.NewRecorder()
			f.h.hostedModelDone(w, r, "saved", tc.warning)
			var view hostedModelView
			if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body)
			}
			if view.Notice == "" || view.Warning != tc.warning {
				t.Fatalf("notice %q, warning %q; want warning %q", view.Notice, view.Warning, tc.warning)
			}
			if tc.warning != "" && strings.Contains(view.Notice, tc.warning) {
				t.Fatal("the warning is in the success notice")
			}
		})
	}
}
