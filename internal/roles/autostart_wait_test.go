// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"strings"
	"testing"
	"time"
)

func TestWaitForWorker(t *testing.T) {
	t.Run("returns once the worker starts", func(t *testing.T) {
		polls := 0
		ready := func() bool { polls++; return polls >= 3 }
		if err := waitForWorker(ready, func() bool { return true }, time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if polls != 3 {
			t.Fatalf("polled %d times, want 3", polls)
		}
	})
	t.Run("stops when the local Hub exits", func(t *testing.T) {
		err := waitForWorker(func() bool { return false }, func() bool { return false }, time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "local Hub stopped") {
			t.Fatalf("got %v", err)
		}
	})
}
