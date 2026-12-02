// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Trust decisions for a project MCP config. An empty decision means the
// user has not been asked about this exact file content yet.
const (
	TrustAllow = "allow"
	TrustDeny  = "deny"
)

// trustFileName is the trust store kept in the user's config directory.
const trustFileName = "mcp_trust.json"

// trustRecord is the decision for one project config path. It applies only
// while the file still hashes to Hash.
type trustRecord struct {
	Hash      string    `json:"sha256"`
	Decision  string    `json:"decision"`
	DecidedAt time.Time `json:"decided_at"`
}

type trustFile struct {
	Projects map[string]trustRecord `json:"projects"`
}

// trustMu serializes read-modify-write cycles on the trust store within
// this process.
var trustMu sync.Mutex

// TrustStorePath returns the path of the trust store, or "" when the user
// config directory is unknown.
func TrustStorePath() string {
	dir := userConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, trustFileName)
}

// HashConfig returns the hex SHA-256 of a config file's content.
func HashConfig(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// normalizeConfigPath makes the trust store key for a config file: absolute,
// cleaned, symlinks resolved when the file exists and, on Windows, lower
// case, so C:/Repo/.mcp.json and c:\repo\.mcp.json share one decision.
func normalizeConfigPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", path, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	return abs, nil
}

// lookupTrust returns the recorded decision for the config at path when the
// content hash still matches, and "" otherwise.
func lookupTrust(path, hash string) string {
	key, err := normalizeConfigPath(path)
	if err != nil {
		return ""
	}
	trustMu.Lock()
	defer trustMu.Unlock()
	tf, err := readTrustFile()
	if err != nil {
		return ""
	}
	rec, ok := tf.Projects[key]
	if !ok || rec.Hash != hash {
		return ""
	}
	return rec.Decision
}

// RecordTrust stores decision (TrustAllow or TrustDeny) for the project
// config's current path and hash. A later change to the file needs a new
// decision.
func RecordTrust(p *ProjectConfig, decision string) error {
	if p == nil {
		return errors.New("no project MCP config to decide on")
	}
	if decision != TrustAllow && decision != TrustDeny {
		return fmt.Errorf("unknown MCP trust decision %q", decision)
	}
	key, err := normalizeConfigPath(p.Path)
	if err != nil {
		return err
	}
	path := TrustStorePath()
	if path == "" {
		return errors.New("cannot find the user config directory for the MCP trust store")
	}
	trustMu.Lock()
	defer trustMu.Unlock()
	tf, err := readTrustFile()
	if err != nil {
		return err
	}
	tf.Projects[key] = trustRecord{Hash: p.Hash, Decision: decision, DecidedAt: time.Now().UTC()}
	data, err := json.MarshalIndent(tf, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding MCP trust store: %w", err)
	}
	if err := writeFileAtomic(path, append(data, '\n')); err != nil {
		return fmt.Errorf("saving MCP trust store: %w", err)
	}
	p.Trust = decision
	return nil
}

// readTrustFile loads the trust store. A missing file is an empty store.
// Callers hold trustMu.
func readTrustFile() (trustFile, error) {
	tf := trustFile{Projects: map[string]trustRecord{}}
	path := TrustStorePath()
	if path == "" {
		return tf, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return tf, nil
	}
	if err != nil {
		return tf, fmt.Errorf("reading MCP trust store: %w", err)
	}
	if err := json.Unmarshal(data, &tf); err != nil {
		return tf, fmt.Errorf("parsing MCP trust store %s: %w", path, err)
	}
	if tf.Projects == nil {
		tf.Projects = map[string]trustRecord{}
	}
	return tf, nil
}

// writeFileAtomic writes data to a private temp file beside path and renames
// it into place, so readers never see a partial store.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("restricting temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("writing temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("syncing temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("closing temp file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}
