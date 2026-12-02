// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/zalando/go-keyring"
)

// CredentialFileName holds credentials when the OS keyring is unavailable,
// which is common on headless Linux hosts and in containers.
const CredentialFileName = "credentials.json"

// CredentialStoreEnv set to "file" keeps every credential in the fallback
// file and never touches the OS keyring. Isolated test profiles use it,
// because pointing HOME at a temp dir does not isolate the OS keyring.
const CredentialStoreEnv = "MUXD_CREDENTIAL_STORE"

// useKeyring reports whether credentials may go to the OS keyring.
func useKeyring() bool {
	return os.Getenv(CredentialStoreEnv) != "file"
}

// credentialFileMu serializes read-modify-write cycles within this process.
var credentialFileMu sync.Mutex

// CredentialFilePath returns the fallback file under the muxd config dir.
func CredentialFilePath() (string, error) {
	dir := ConfigDir()
	if dir == "" {
		return "", errors.New("could not determine the muxd config directory")
	}
	return filepath.Join(dir, CredentialFileName), nil
}

// GetCredential reads a secret from the OS keyring, then from the fallback
// file. It returns keyring.ErrNotFound when neither location has it.
func GetCredential(service, user string) (string, error) {
	err := keyring.ErrNotFound
	if useKeyring() {
		var value string
		if value, err = osKeyring.Get(service, user); err == nil {
			return value, nil
		}
	}
	saved, fileErr := readCredentialFile()
	if fileErr != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return "", fmt.Errorf("reading %s: %w", CredentialFileName, fileErr)
		}
		return "", fmt.Errorf("operating system credential store: %v; reading %s: %w", err, CredentialFileName, fileErr)
	}
	if value, ok := saved[service][user]; ok {
		return value, nil
	}
	return "", keyring.ErrNotFound
}

// SetCredential saves a secret in the OS keyring. When the keyring is
// unavailable it writes the fallback file instead and prints a one-line
// notice naming where the credential went.
func SetCredential(service, user, value string, notice io.Writer) error {
	if useKeyring() {
		if err := osKeyring.Set(service, user, value); err == nil {
			return nil
		}
	}
	path, err := CredentialFilePath()
	if err != nil {
		return err
	}
	err = updateCredentialFile(func(saved map[string]map[string]string) {
		if saved[service] == nil {
			saved[service] = map[string]string{}
		}
		saved[service][user] = value
	})
	if err != nil {
		return err
	}
	if notice != nil && useKeyring() {
		fmt.Fprintf(notice, "The operating system credential store is unavailable; saved the credential to %s\n", path)
	}
	return nil
}

// DeleteCredential removes a secret from both the OS keyring and the
// fallback file. A missing secret is not an error.
func DeleteCredential(service, user string) error {
	var keyErr error
	if useKeyring() {
		keyErr = osKeyring.Delete(service, user)
	}
	fileErr := updateCredentialFile(func(saved map[string]map[string]string) {
		delete(saved[service], user)
		if len(saved[service]) == 0 {
			delete(saved, service)
		}
	})
	if fileErr != nil {
		return fileErr
	}
	// An unavailable keyring holds nothing to delete. Only a secret that is
	// still readable there means the removal failed.
	if keyErr != nil && !errors.Is(keyErr, keyring.ErrNotFound) {
		if _, err := osKeyring.Get(service, user); err == nil {
			return fmt.Errorf("removing from the operating system credential store: %w", keyErr)
		}
	}
	return nil
}

func readCredentialFile() (map[string]map[string]string, error) {
	path, err := CredentialFilePath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	saved := map[string]map[string]string{}
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return saved, nil
}

// updateCredentialFile applies change and rewrites the file atomically with
// mode 0600. It removes the file once it holds no credentials.
func updateCredentialFile(change func(map[string]map[string]string)) error {
	credentialFileMu.Lock()
	defer credentialFileMu.Unlock()
	path, err := CredentialFilePath()
	if err != nil {
		return err
	}
	saved, err := readCredentialFile()
	if err != nil {
		return err
	}
	change(saved)
	if len(saved) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing %s: %w", path, err)
		}
		return nil
	}
	raw, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding credentials: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	if err := writePrivateFile(path, raw); err != nil {
		return fmt.Errorf("saving credentials: %w", err)
	}
	return nil
}
