// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import "testing"

func TestLoggedPath(t *testing.T) {
	tests := []struct{ path, want string }{
		{"/join/s3cr3t-value", "/join/[redacted]"},
		{"/reset/s3cr3t-value", "/reset/[redacted]"},
		{"/join/", "/join/"},
		{"/access/members", "/access/members"},
		{"/", "/"},
	}
	for _, tt := range tests {
		if got := loggedPath(tt.path); got != tt.want {
			t.Errorf("loggedPath(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}
