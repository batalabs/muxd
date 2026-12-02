// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// UpdateAvailableMsg is sent when a newer version is found on GitHub.
type UpdateAvailableMsg struct {
	Latest string
}

// CheckForUpdate queries the GitHub releases API in the background
// and sends an UpdateAvailableMsg if a newer version exists.
func CheckForUpdate(currentVersion string) tea.Cmd {
	return func() tea.Msg {
		latest, err := fetchLatestRelease()
		if err != nil || latest == "" {
			return nil
		}
		if isNewer(latest, currentVersion) {
			return UpdateAvailableMsg{Latest: latest}
		}
		return nil
	}
}

func fetchLatestRelease() (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("https://api.github.com/repos/batalabs/muxd/releases/latest")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", err
	}
	return release.TagName, nil
}

// isNewer checks if latest is a newer version than current.
// Compares simple semver: v1.2.3 > v1.2.2
func isNewer(latest, current string) bool {
	latest = strings.TrimPrefix(latest, "v")
	current = strings.TrimPrefix(current, "v")

	// Strip anything after a dash (pre-release/build metadata).
	if i := strings.IndexByte(current, '-'); i >= 0 {
		current = current[:i]
	}
	if i := strings.IndexByte(latest, '-'); i >= 0 {
		latest = latest[:i]
	}

	lParts := strings.Split(latest, ".")
	cParts := strings.Split(current, ".")

	for i := 0; i < len(lParts) && i < len(cParts); i++ {
		if lParts[i] > cParts[i] {
			return true
		}
		if lParts[i] < cParts[i] {
			return false
		}
	}
	return len(lParts) > len(cParts)
}
