// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
	tea "github.com/charmbracelet/bubbletea"
)

type setupOption struct {
	id, label, description string
}

var localSetupOptions = []setupOption{
	{"openai", "OpenAI API key", "OpenAI API billing"},
	{"ollama", "Ollama", "Local models"},
	{"anthropic", "Anthropic", "API key"},
	{"deepinfra", "DeepInfra", "API key"},
	{"fireworks", "Fireworks AI", "API key"},
	{"grok", "Grok", "API key"},
	{"mistral", "Mistral", "API key"},
	{"zai", "Z.AI", "API key"},
}

type setupPicker struct {
	theme      cliui.Theme
	title      string
	options    []setupOption
	selected   map[string]bool
	cursor     int
	height     int
	multiple   bool
	allowEmpty bool
	confirmed  bool
}

func (m setupPicker) Init() tea.Cmd { return nil }

func (m setupPicker) Update(input tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := input.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "up":
			m.cursor = max(0, m.cursor-1)
		case "down":
			m.cursor = min(len(m.options)-1, m.cursor+1)
		case " ":
			if m.multiple {
				id := m.options[m.cursor].id
				m.selected[id] = !m.selected[id]
			}
		case "enter":
			if m.allowEmpty || len(m.result()) != 0 {
				m.confirmed = true
				return m, tea.Quit
			}
		case "esc", "ctrl+c":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m setupPicker) result() []string {
	if !m.multiple {
		return []string{m.options[m.cursor].id}
	}
	var result []string
	for _, option := range m.options {
		if m.selected[option.id] {
			result = append(result, option.id)
		}
	}
	return result
}

func (m setupPicker) View() string {
	if m.confirmed {
		return ""
	}
	var out strings.Builder
	fmt.Fprintln(&out, "  "+m.theme.Title.Render("muxd  /  Worker models"))
	fmt.Fprintln(&out, "\n  "+m.title+"\n")
	visible := len(m.options)
	if m.height > 0 {
		visible = min(visible, max(1, m.height-7))
	}
	start := max(0, m.cursor-visible+1)
	for index := start; index < start+visible; index++ {
		option := m.options[index]
		caret, check := "  ", ""
		if index == m.cursor {
			caret = m.theme.Accent.Render("›") + " "
		}
		if m.multiple {
			check = "[ ] "
			if m.selected[option.id] {
				check = m.theme.Accent.Render("[x]") + " "
			}
		}
		fmt.Fprintln(&out, "  "+caret+check+option.label+"  "+m.theme.Muted.Render(option.description))
	}
	help := "↑/↓ Move   Enter Confirm   Esc Cancel"
	if m.multiple {
		help = "↑/↓ Move   Space Toggle   Enter Continue   Esc Cancel"
	}
	fmt.Fprintln(&out, "\n  "+m.theme.Muted.Render(help))
	return out.String()
}

func pickSetupOptions(theme cliui.Theme, title string, options []setupOption, preferred string, multiple, allowEmpty bool) ([]string, error) {
	picker := setupPicker{
		theme: theme, title: title, options: options,
		selected: make(map[string]bool), multiple: multiple, allowEmpty: allowEmpty,
	}
	for i, option := range options {
		if option.id == preferred {
			picker.cursor = i
			break
		}
	}
	result, err := tea.NewProgram(picker, tea.WithInput(os.Stdin), tea.WithOutput(os.Stdout)).Run()
	if err != nil {
		return nil, err
	}
	finished := result.(setupPicker)
	if !finished.confirmed {
		return nil, errors.New("setup canceled")
	}
	return finished.result(), nil
}

func localSetupModels(prefs config.Preferences) map[string]string {
	models := maps.Clone(prefs.LocalModels)
	if models == nil {
		models = make(map[string]string)
	}
	name, _ := provider.ResolveProviderAndModel(prefs.Model, prefs.Provider)
	if name != "" && prefs.Model != "" {
		models[name] = prefs.Model
	}
	return models
}

func setLocalSetupDefault(prefs *config.Preferences, id string) {
	prefs.Provider, prefs.Model = id, prefs.LocalModels[id]
}

func setupReadyOptions(prefs config.Preferences) []setupOption {
	var ready []setupOption
	for _, option := range localSetupOptions {
		if model := prefs.LocalModels[option.id]; model != "" {
			option.description = model
			ready = append(ready, option)
		}
	}
	return ready
}

func configureLocalPicker() error {
	prefs := config.LoadPreferences()
	previousProvider, previousModel := prefs.Provider, prefs.Model
	prefs.LocalModels = localSetupModels(prefs)
	preferred, _ := provider.ResolveProviderAndModel(prefs.Model, prefs.Provider)
	available := append([]setupOption(nil), localSetupOptions...)
	for i, option := range available {
		if prefs.LocalModels[option.id] != "" {
			available[i].description += " · configured"
		}
	}
	theme := cliui.New(os.Stdout)
	selection, err := pickSetupOptions(theme, "Choose providers to configure", available, preferred, true, len(setupReadyOptions(prefs)) > 0)
	if err != nil {
		return err
	}
	input := bufio.NewReader(os.Stdin)
	for _, id := range selection {
		for _, option := range localSetupOptions {
			if option.id == id {
				fmt.Println("  " + theme.Title.Render(option.label))
				break
			}
		}
		model, err := promptProviderSettings(input, &prefs, id, prefs.LocalModels[id])
		if err != nil {
			return err
		}
		prefs.LocalModels[id] = model
	}
	ready := setupReadyOptions(prefs)
	if len(ready) == 0 {
		return errors.New("set up at least one provider")
	}
	defaultChoice, err := pickSetupOptions(theme, "Choose the default for this worker", ready, preferred, false, false)
	if err != nil {
		return err
	}
	setLocalSetupDefault(&prefs, defaultChoice[0])
	if err := config.SavePreferences(prefs); err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	for _, option := range ready {
		if option.id == defaultChoice[0] {
			fmt.Println("  " + theme.Accent.Render("✓  Default saved") + "  " + option.label)
			break
		}
	}
	fmt.Println("  Run muxd worker config to change the worker's models.")
	if (prefs.Provider != previousProvider || prefs.Model != previousModel) && localDaemonReady() {
		fmt.Println("  Run muxd stop before opening the terminal to apply the new model to your running local worker.")
	}
	return nil
}
