// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"slices"
	"testing"
)

func TestStore_RunningTitles(t *testing.T) {
	st := testStore(t)
	add := func(title string, pid int, finish bool) {
		t.Helper()
		sess, err := st.CreateSession(t.TempDir(), "model")
		if err != nil {
			t.Fatal(err)
		}
		if err := st.UpdateSessionTitle(sess.ID, title); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ClaimSubmission(sess.ID, "key-"+title, "digest", pid, ""); err != nil {
			t.Fatal(err)
		}
		if finish {
			if err := st.FinishSubmission(sess.ID, "key-"+title, "completed"); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("running here", 100, false)
	add("finished here", 100, true)
	add("left by a stopped process", 99, false)

	tests := []struct {
		name string
		pid  int
		want []string
	}{
		{"lists unfinished turns of the live process", 100, []string{"running here"}},
		{"a stopped process's leftovers belong to it alone", 99, []string{"left by a stopped process"}},
		{"nothing for a process with no turns", 7, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := st.RunningTitles(tt.pid)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("RunningTitles(%d) = %v, %v; want %v", tt.pid, got, err, tt.want)
			}
		})
	}
}
