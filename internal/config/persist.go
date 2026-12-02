// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// LoadPreferences reads preferences from ~/.config/muxd/config.json and the
// keys from the credential store. If preferences.json also exists (legacy),
// it merges both files -values from preferences.json take priority -then
// saves the merged result to config.json and removes the old file. Keys that
// older versions kept in either file move to the credential store and
// config.json is rewritten without them.
func LoadPreferences() Preferences {
	dir := ConfigDir()
	if dir == "" {
		return DefaultPreferences()
	}

	configPath := filepath.Join(dir, "config.json")
	legacyPath := filepath.Join(dir, "preferences.json")

	p := DefaultPreferences()
	var legacyKeys SecretFields

	// Load config.json if it exists
	configLoaded := false
	if data, err := os.ReadFile(configPath); err == nil {
		// Strip UTF-8 BOM that Windows editors (e.g. Notepad) may add
		data = stripBOM(data)
		if err := json.Unmarshal(data, &p); err != nil {
			fmt.Fprintf(os.Stderr, "config: parse %s: %v\n", configPath, err)
		} else {
			configLoaded = true
			if err := json.Unmarshal(data, &legacyKeys); err != nil {
				fmt.Fprintf(os.Stderr, "config: parse keys in %s: %v\n", configPath, err)
			}
		}
		warnInsecurePermissions(configPath)
	}

	// Only sanitize and re-save if we successfully loaded the config.
	// This prevents overwriting the user's file with defaults on parse errors.
	needsSave := configLoaded && sanitizePreferences(&p)

	// If legacy preferences.json exists, merge it (values win over config.json)
	// then delete the legacy file
	mergedLegacy := false
	if data, err := os.ReadFile(legacyPath); err == nil {
		data = stripBOM(data)
		legacy := DefaultPreferences()
		var keys SecretFields
		if json.Unmarshal(data, &legacy) == nil && json.Unmarshal(data, &keys) == nil {
			mergePreferences(&p, &legacy)
			mergeSecretFields(&legacyKeys, keys)
			mergedLegacy = true
		}
	}

	if loadSecrets(&p, legacyKeys) && configLoaded {
		needsSave = true
	}
	if needsSave || mergedLegacy {
		if err := SavePreferences(p); err != nil {
			fmt.Fprintf(os.Stderr, "config: save migrated config: %v\n", err)
		} else if mergedLegacy {
			if err := os.Remove(legacyPath); err != nil {
				fmt.Fprintf(os.Stderr, "config: remove legacy %s: %v\n", legacyPath, err)
			}
		}
	}

	return applyEnvOverrides(p)
}

// applyEnvOverrides sets preferences from environment variables.
// Env vars take priority over config.json values — this is the Docker-friendly path.
func applyEnvOverrides(p Preferences) Preferences {
	if v := os.Getenv("MUXD_MODEL"); v != "" {
		p.Model = v
	}
	if v := os.Getenv("MUXD_PROVIDER"); v != "" {
		p.Provider = v
	}
	if v := os.Getenv("MUXD_BIND"); v != "" {
		p.DaemonBindAddress = v
	}
	return p
}

// mergePreferences copies non-empty values from src into dst.
func mergePreferences(dst, src *Preferences) {
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.ModelCompact != "" {
		dst.ModelCompact = src.ModelCompact
	}
	if src.ModelTitle != "" {
		dst.ModelTitle = src.ModelTitle
	}
	if src.ModelTags != "" {
		dst.ModelTags = src.ModelTags
	}
	if src.ModelConsult != "" {
		dst.ModelConsult = src.ModelConsult
	}
	if src.Provider != "" {
		dst.Provider = src.Provider
	}
	if src.ZAICodingPlan {
		dst.ZAICodingPlan = true
	}
	if src.SchedulerAllowedTools != "" {
		dst.SchedulerAllowedTools = src.SchedulerAllowedTools
	}
	if src.ToolsDisabled != "" {
		dst.ToolsDisabled = src.ToolsDisabled
	}
	if src.OllamaURL != "" {
		dst.OllamaURL = src.OllamaURL
	}
	if src.DaemonBindAddress != "" {
		dst.DaemonBindAddress = src.DaemonBindAddress
	}
	for _, spec := range secretSpecs {
		if v := *spec.field(src); v != "" {
			*spec.field(dst) = v
		}
	}
	// Booleans: copy from src (they represent the user's last settings)
	dst.FooterTokens = src.FooterTokens
	dst.FooterCost = src.FooterCost
	dst.FooterCwd = src.FooterCwd
	dst.FooterSession = src.FooterSession
	dst.FooterKeybindings = src.FooterKeybindings
	if src.FooterEmoji != "" {
		dst.FooterEmoji = src.FooterEmoji
	}
	if src.SpinnerStyle != "" {
		dst.SpinnerStyle = src.SpinnerStyle
	}
}

// SavePreferences writes preferences to ~/.config/muxd/config.json and saves
// keys changed in memory to the credential store. config.json never holds a
// key unless the credential store refuses it.
func SavePreferences(p Preferences) error {
	dir := ConfigDir()
	if dir == "" {
		return fmt.Errorf("could not determine config directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}
	// Keys go to the credential store. Only a key the store refuses is
	// written here, so that it is never lost.
	keep := persistSecrets(p)
	data, err := json.MarshalIndent(struct {
		Preferences
		SecretFields
	}{p, keep}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}
	return writePrivateFile(filepath.Join(dir, "config.json"), data)
}

// writePrivateFile replaces path with data through a temporary file that is
// created with mode 0600 and renamed into place. os.WriteFile would keep the
// mode of an existing file, leaving secrets readable by others, and a crash
// mid-write would truncate the config.
func writePrivateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp config: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp config: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return fmt.Errorf("restricting temp config: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replacing %s: %w", filepath.Base(path), err)
	}
	return nil
}

// stripBOM removes a UTF-8 BOM prefix if present. Windows editors like
// Notepad may add a BOM which breaks JSON parsing.
func stripBOM(data []byte) []byte {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return data[3:]
	}
	return data
}

// warnInsecurePermissions prints a warning to stderr if the config file is
// readable by group or others. On Windows, file permission bits don't map
// to ACLs, so the check is skipped.
func warnInsecurePermissions(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(os.Stderr, "WARNING: %s is readable by others (mode %o). Run: chmod 600 %s\n",
			path, info.Mode().Perm(), path)
	}
}

// ConfigFilePath returns the absolute path to config.json.
func ConfigFilePath() string {
	dir := ConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "config.json")
}

// PreferencesFilePath is an alias for ConfigFilePath (legacy name).
//
// Deprecated: use ConfigFilePath.
func PreferencesFilePath() string {
	return ConfigFilePath()
}
