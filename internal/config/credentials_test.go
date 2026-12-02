// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestCredentialStoreEnv_fileKeepsKeyringUntouched(t *testing.T) {
	dir := useTempConfigDir(t)
	keyring.MockInit()
	t.Setenv(CredentialStoreEnv, "file")

	if err := SetCredential("svc", "user", "secret", io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.Get("svc", "user"); err == nil {
		t.Fatal("secret reached the OS keyring, want the file only")
	}
	if _, err := os.Stat(filepath.Join(dir, CredentialFileName)); err != nil {
		t.Fatalf("credentials file not written: %v", err)
	}
	if got, err := GetCredential("svc", "user"); err != nil || got != "secret" {
		t.Fatalf("GetCredential = %q, %v", got, err)
	}

	// A secret that exists only in the keyring is invisible in file mode.
	if err := keyring.Set("svc", "other", "keyring-only"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetCredential("svc", "other"); err == nil {
		t.Fatal("file mode read the OS keyring")
	}

	if err := DeleteCredential("svc", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetCredential("svc", "user"); err == nil {
		t.Fatal("secret still readable after delete")
	}
	if got, _ := keyring.Get("svc", "other"); got != "keyring-only" {
		t.Fatal("file mode deleted from the OS keyring")
	}
}
