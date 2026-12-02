// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A keyring that never answers must not hang muxd: the call gives up, later
// calls skip the keyring, and credentials go to the file instead.
func TestCredentials_UnresponsiveKeyringFallsBackToTheFile(t *testing.T) {
	t.Setenv(CredentialStoreEnv, "")
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	var calls atomic.Int32
	hang := func() { calls.Add(1); <-block }
	prev := osKeyring
	osKeyring = newKeyringStore(50*time.Millisecond,
		func(string, string) (string, error) { hang(); return "", nil },
		func(string, string, string) error { hang(); return nil },
		func(string, string) error { hang(); return nil })
	t.Cleanup(func() { osKeyring = prev })

	start := time.Now()
	if err := SetCredential("muxd test", "user", "fixture-secret", nil); err != nil {
		t.Fatalf("SetCredential: %v", err)
	}
	got, err := GetCredential("muxd test", "user")
	if err != nil || got != "fixture-secret" {
		t.Fatalf("GetCredential = %q, %v", got, err)
	}
	if err := DeleteCredential("muxd test", "user"); err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("took %v; the hung keyring was waited on more than once", elapsed)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("the keyring was asked %d times after it hung, want 1", n)
	}
	if _, err := osKeyring.Get("x", "y"); !errors.Is(err, errKeyringUnresponsive) {
		t.Fatalf("Get after hanging = %v", err)
	}
}
