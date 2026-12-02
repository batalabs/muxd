// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/domain"
)

// keyBinding documents one keyboard shortcut. It is the single source for
// the welcome screen, /help and /help keys, so keep it in step with keys.go.
type keyBinding struct {
	Keys   string
	Action string
	Main   bool // shown on the /help overview, not only /help keys
}

var keyBindings = []keyBinding{
	{"Enter", "send your message", true},
	{"Ctrl+J", "new line in your message", true},
	{"Tab", "complete a /command or @file path", true},
	{"Shift+Tab", "switch permission mode: ask, accept-edits, full-auto (in a completion list: previous)", true},
	{"↑ / ↓", "previous and next messages you sent", true},
	{"Esc", "stop the agent, or clear what you typed", true},
	{"Ctrl+C", "stop the agent; on an empty prompt, press twice to quit", true},
	{"Ctrl+D", "quit (on an empty prompt)", false},
	{"Ctrl+R", "open a past session", true},
	{"Ctrl+O", "show or hide details of the last tool summary", true},
	{"Ctrl+Y", "copy the last reply", true},
	{"Ctrl+K", "copy the whole conversation", false},
	{"Drag", "select text; it is copied when you let go (drag to the top or bottom edge to scroll)", true},
	{"Ctrl+S", "let the terminal select instead (Esc to finish)", false},
	{"Ctrl+V, Insert", "paste", false},
	{"Ctrl+A / Ctrl+E", "start or end of the line (also Home / End)", false},
	{"PgUp / PgDn, wheel", "scroll the conversation", false},
	{"F2", "show or hide the activity panel", true},
	{"F3", "choose a worker (shared Hub)", false},
	{"F4", "open the dashboard in your browser", true},
	{":", "on an empty prompt, type a command without the slash", false},
}

var (
	helpKey     = KeyHintStyle
	helpCommand = lipgloss.NewStyle().Foreground(colText)
	helpTitle   = lipgloss.NewStyle().Foreground(colText).Bold(true)
	helpSection = lipgloss.NewStyle().Foreground(colDim).Bold(true)
)

// renderHelp answers /help, /help keys and /help <command>.
func renderHelp(topic string) (string, bool) {
	topic = strings.TrimSpace(strings.ToLower(topic))
	switch topic {
	case "":
		return renderHelpOverview(), true
	case "keys", "keyboard", "shortcuts":
		return renderKeysHelp(), true
	}
	command, ok := domain.FindCommand(strings.Fields(topic)[0])
	if !ok {
		return "", false
	}
	return renderCommandHelp(command), true
}

func renderHelpOverview() string {
	var b strings.Builder
	b.WriteString(helpTitle.Render("muxd help") + "\n")
	b.WriteString(FooterMeta.Render("Type what you want and press Enter. Mention files with @path.") + "\n")
	b.WriteString(FooterMeta.Render("Commands start with /. Tab completes them. /help <command> explains one.") + "\n")
	groups := make(map[string][]domain.CommandDef)
	for _, c := range domain.CommandHelp() {
		groups[c.Group] = append(groups[c.Group], c)
	}
	for _, g := range domain.CommandGroups {
		if len(groups[g.Key]) == 0 {
			continue
		}
		b.WriteString("\n" + helpSection.Render(g.Label) + "\n")
		for _, c := range groups[g.Key] {
			b.WriteString("  " + helpCommand.Render(padRight(c.Name, 15)) + FooterMeta.Render(c.Description) + "\n")
		}
	}
	b.WriteString("\n" + helpSection.Render("Keys") + "\n")
	for _, k := range keyBindings {
		if k.Main {
			b.WriteString("  " + helpKey.Render(padRight(k.Keys, 15)) + FooterMeta.Render(k.Action) + "\n")
		}
	}
	b.WriteString(FooterMeta.Render("  /help keys lists every shortcut."))
	return b.String()
}

func renderKeysHelp() string {
	var b strings.Builder
	b.WriteString(helpTitle.Render("Keyboard shortcuts") + "\n")
	for _, k := range keyBindings {
		b.WriteString("  " + helpKey.Render(padRight(k.Keys, 20)) + FooterMeta.Render(k.Action) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderCommandHelp(c domain.CommandDef) string {
	var b strings.Builder
	usage := c.Name
	if c.Usage != "" {
		usage += " " + c.Usage
	}
	b.WriteString(helpCommand.Render(usage) + "\n")
	b.WriteString(FooterMeta.Render(capitalize(c.Description)+".") + "\n")
	if c.Details != "" {
		for _, line := range strings.Split(c.Details, "\n") {
			b.WriteString(FooterMeta.Render("  "+line) + "\n")
		}
	}
	if len(c.Aliases) > 0 {
		b.WriteString(FooterMeta.Render("Also: "+strings.Join(c.Aliases, ", ")) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func padRight(s string, width int) string {
	if n := lipgloss.Width(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s + " "
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
