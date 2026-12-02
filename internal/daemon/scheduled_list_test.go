// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"testing"
	"time"
)

func TestScheduledJobInfos(t *testing.T) {
	srv, st := newTestServer(t)
	at := time.Now().Add(time.Hour)
	if _, err := st.CreateScheduledToolJob("sms_send", map[string]any{"to": "x"}, at, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateScheduledToolJob("web_fetch", map[string]any{"url": "x"}, at, ""); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		toolName string
		want     int
	}{
		{name: "empty tool name lists every job", toolName: "", want: 2},
		{name: "tool name filters jobs", toolName: "sms_send", want: 1},
		{name: "unknown tool lists nothing", toolName: "nope", want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := srv.scheduledJobInfos(tc.toolName, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d jobs, want %d", len(got), tc.want)
			}
		})
	}
}
