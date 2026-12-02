// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"io"

	"github.com/batalabs/muxd/internal/config"
)

// The credential store lives in config so the built-in Hub's saved model keys
// and the CLI sign-ins share one fallback file and its lock.

func credentialFilePath() (string, error) { return config.CredentialFilePath() }

func getCredential(service, user string) (string, error) { return config.GetCredential(service, user) }

func setCredential(service, user, value string, notice io.Writer) error {
	return config.SetCredential(service, user, value, notice)
}

func deleteCredential(service, user string) error { return config.DeleteCredential(service, user) }
