// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

func (m Model) handleConfigPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if keyIsUp(msg) {
		m.configPicker.MoveUp()
		return m, nil
	}
	if keyIsDown(msg) {
		m.configPicker.MoveDown()
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		if m.configPicker.mode == configPickerGroups {
			m.configPicker.Dismiss()
			m.configPicker = nil
			return m, nil
		}
		m.configPicker.Back()
		return m, nil
	case tea.KeyEnter:
		switch m.configPicker.mode {
		case configPickerGroups:
			m.configPicker.EnterGroup()
			return m, nil
		case configPickerKeys:
			entry := m.configPicker.selectedEntry()
			if entry == nil {
				return m, nil
			}
			key := entry.Key
			if key == "footer.emoji" {
				m.configPicker.Dismiss()
				m.configPicker = nil
				m.emojiPicker = NewEmojiPicker(m.Prefs.FooterEmoji)
				return m, nil
			}
			if key == "theme.spinner" {
				m.configPicker.Dismiss()
				m.configPicker = nil
				m.spinnerPicker = NewSpinnerPicker(m.Prefs.Get("theme.spinner"))
				return m, nil
			}
			if isBoolConfigKey(key) {
				cur, _ := config.ParseBoolish(m.Prefs.Get(key))
				next := "true"
				if cur {
					next = "false"
				}
				if err := m.Prefs.Set(key, next); err != nil {
					return m, PrintToScrollback(m.renderError("Config update failed: " + err.Error()))
				}
				if err := config.SavePreferences(m.Prefs); err != nil {
					return m, PrintToScrollback(m.renderError("Config save failed: " + err.Error()))
				}
				syncCmd := m.applyConfigSetting(key, next)
				m.configPicker.Refresh(m.Prefs)
				return m, syncCmd
			}
			m.configPicker.StartEdit(key, m.configEditInitialValue(key))
			return m, nil
		case configPickerEdit:
			key, val, ok := m.configPicker.CommitEdit()
			if !ok {
				return m, nil
			}
			if err := m.validateConfigInput(key, val); err != nil {
				return m, PrintToScrollback(m.renderError("Invalid value: " + err.Error()))
			}
			if err := m.Prefs.Set(key, val); err != nil {
				return m, PrintToScrollback(m.renderError("Config update failed: " + err.Error()))
			}
			if err := config.SavePreferences(m.Prefs); err != nil {
				return m, PrintToScrollback(m.renderError("Config save failed: " + err.Error()))
			}
			syncCmd := m.applyConfigSetting(key, val)
			m.configPicker.Refresh(m.Prefs)
			return m, syncCmd
		}
	case tea.KeySpace:
		if m.configPicker.mode == configPickerEdit {
			m.configPicker.AppendEdit(' ')
		}
		return m, nil
	case tea.KeyBackspace, tea.KeyDelete:
		if m.configPicker.mode == configPickerEdit {
			m.configPicker.BackspaceEdit()
		}
		return m, nil
	default:
		if m.configPicker.mode == configPickerEdit && msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
			for _, r := range msg.Runes {
				m.configPicker.AppendEdit(r)
			}
		}
		return m, nil
	}
	return m, nil
}

// applyDisabledToolsSetting stores the disabled tools locally and returns a
// command that sends them to the worker, when there is one.
func (m *Model) applyDisabledToolsSetting(disabled map[string]bool) tea.Cmd {
	disabledCSV := disabledToolsCSV(disabled)
	m.Prefs.ToolsDisabled = disabledCSV
	if m.Daemon != nil {
		return workerWritesCmd(m.setConfigWrite("tools.disabled", disabledCSV, "set disabled tools config"))
	}
	if err := config.SavePreferences(m.Prefs); err != nil {
		fmt.Fprintf(os.Stderr, "tui: save preferences: %v\n", err)
	}
	return nil
}

// setConfigWrite sends one config value to the worker.
func (m Model) setConfigWrite(key, value, label string) workerWrite {
	d := m.Daemon
	return workerWrite{label: label, run: func() error {
		_, err := d.SetConfig(key, value)
		return err
	}}
}

func mapsEqualBool(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

func disabledToolsCSV(disabled map[string]bool) string {
	var out []string
	for name, off := range disabled {
		if off {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return ""
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// applyConfigSetting applies a changed setting to the running terminal and
// returns a command that sends it to the worker, so a slow worker cannot
// freeze the terminal.
func (m *Model) applyConfigSetting(key, value string) tea.Cmd {
	var writes []workerWrite
	syncKey := func() {
		if m.Daemon != nil {
			writes = append(writes, m.setConfigWrite(key, value, "set config "+key))
		}
	}
	// API key changed -update daemon and local state
	if strings.HasSuffix(key, ".api_key") {
		syncKey()
		provName := strings.TrimSuffix(key, ".api_key")
		if resolved, rerr := config.LoadProviderAPIKey(m.Prefs, provName); rerr == nil {
			m.APIKey = resolved
		}
	}
	// Model changed -resolve provider, update runtime
	if key == "model" {
		name := value
		currentProvName := ""
		if m.Provider != nil {
			currentProvName = m.Provider.Name()
		}
		newProvName, newID := provider.ResolveProviderAndModel(name, currentProvName)
		if newProvName != currentProvName {
			if newProv, provErr := provider.GetProvider(newProvName); provErr == nil {
				m.Provider = newProv
			}
			if newKey, keyErr := config.LoadProviderAPIKey(m.Prefs, newProvName); keyErr == nil {
				m.APIKey = newKey
			}
		}
		m.modelID = newID
		m.modelLabel = name
		// Keep prefs.Provider in sync so restarts resolve correctly.
		m.Prefs.Provider = newProvName
		if err := config.SavePreferences(m.Prefs); err != nil {
			fmt.Fprintf(os.Stderr, "tui: save prefs: %v\n", err)
		}
		if d := m.Daemon; d != nil && m.Session != nil {
			sessionID := m.Session.ID
			writes = append(writes, workerWrite{label: "set model", run: func() error {
				return d.SetModel(sessionID, name, newID)
			}})
		}
	}
	if key == "ollama.url" {
		provider.SetOllamaBaseURL(value)
		syncKey()
	}
	if key == "zai.coding_plan" {
		b, _ := config.ParseBoolish(value)
		provider.SetZAICodingPlan(b)
		syncKey()
	}
	if strings.HasPrefix(key, "x.") {
		syncKey()
	}
	if key == "scheduler.allowed_tools" {
		syncKey()
	}
	if key == "tools.disabled" {
		syncKey()
	}
	if key == "theme.spinner" {
		m.spinner.Spinner = spinnerByName(value)
		syncKey()
	}
	return workerWritesCmd(writes...)
}

func (m Model) validateConfigInput(key, value string) error {
	value = config.SanitizeValue(value)
	switch key {
	case "model":
		currentProvName := ""
		if m.Provider != nil {
			currentProvName = m.Provider.Name()
		}
		resolvedProv, modelID := provider.ResolveProviderAndModel(value, currentProvName)
		if strings.TrimSpace(modelID) == "" {
			return fmt.Errorf("model cannot be empty")
		}
		// Warn if the resolved provider has no API key -the user likely
		// intended a different provider but typed a bare model name.
		if resolvedProv != "ollama" && !strings.Contains(value, "/") {
			if _, keyErr := config.LoadProviderAPIKey(m.Prefs, resolvedProv); keyErr != nil {
				return fmt.Errorf("model %q resolved to %s but no API key is set; use %s/%s to specify provider explicitly",
					value, resolvedProv, resolvedProv, value)
			}
		}
	case "tools.disabled":
		disabled := config.Preferences{ToolsDisabled: value}.DisabledToolsSet()
		for name := range disabled {
			if _, ok := tools.FindTool(name); !ok {
				return fmt.Errorf("unknown tool: %s", name)
			}
		}
	case "scheduler.allowed_tools":
		allowed := config.Preferences{SchedulerAllowedTools: value}.ScheduledAllowedToolsSet()
		for name := range allowed {
			if _, ok := tools.FindTool(name); !ok {
				return fmt.Errorf("unknown tool: %s", name)
			}
		}
	case "theme.spinner":
		if _, ok := config.NormalizeSpinnerStyle(value); !ok {
			return fmt.Errorf("invalid spinner style: %s", value)
		}
	}
	return nil
}

func isBoolConfigKey(key string) bool {
	switch key {
	case "footer.tokens", "footer.cost", "footer.cwd", "footer.session", "footer.keybindings", "show_diffs", "suggestions":
		return true
	default:
		return false
	}
}

func (m Model) configEditInitialValue(key string) string {
	if config.IsSecretKey(key) {
		return ""
	}
	return m.Prefs.Get(key)
}
