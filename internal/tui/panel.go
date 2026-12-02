// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/config"
)

// rightPaneState represents the three pane visibility states. Cycled via F2.
type rightPaneState int

const (
	rightPaneHidden rightPaneState = iota
	rightPaneNarrow
	rightPaneWide
)

const (
	rightPaneNarrowWidth = 26
	rightPaneWideWidth   = 40
	rightAutoHideBelow   = 120
)

// togglePane cycles the right pane through hidden → narrow → wide → hidden
// when action is "right". "reset" forces narrow (used after terminal resize
// or when the user wants the pane back from a hidden state without cycling).
func togglePane(m Model, action string) Model {
	switch action {
	case "right":
		m.rightPaneState = (m.rightPaneState + 1) % 3
	case "reset":
		m.rightPaneState = rightPaneNarrow
	}
	return m
}

// savePaneStateCmd persists current pane state to preferences.
func savePaneStateCmd(m Model) tea.Cmd {
	return func() tea.Msg {
		m.Prefs.TUIRightPaneOpen = m.rightPaneState != rightPaneHidden
		if err := config.SavePreferences(m.Prefs); err != nil {
			return AppendViewMsg{Text: m.renderError("save pane state: " + err.Error())}
		}
		return nil
	}
}

// paneWidths holds the computed pixel widths for each zone of the layout.
type paneWidths struct {
	right int // 0 means hidden
	chat  int
}

// computePaneWidths returns the column widths for right/chat given
// the terminal width and the user's pane preferences. Auto-collapse rules
// apply: below 120 cols the right pane hides regardless of preference.
func computePaneWidths(termWidth int, state rightPaneState) paneWidths {
	effective := state
	if termWidth < rightAutoHideBelow {
		effective = rightPaneHidden
	}
	pw := paneWidths{}
	switch effective {
	case rightPaneNarrow:
		pw.right = rightPaneNarrowWidth
	case rightPaneWide:
		pw.right = rightPaneWideWidth
	}
	pw.chat = termWidth - pw.right
	if pw.chat < 0 {
		pw.chat = 0
	}
	return pw
}

// sectionHeader renders a small uppercase section label, like the
// dashboard's card labels.
func sectionHeader(label string, _ int) string {
	return PaneChipStyle.Render(strings.ToUpper(label))
}

// reversedStrings returns a copy of s in reverse order (newest first for
// recent-tools display).
func reversedStrings(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}

// mcpServersFromToolNames extracts distinct MCP server names from a slice of
// fully-qualified MCP tool names like "mcp__github__create_issue". Returns
// the deduped sorted list of server names (e.g. ["github", "sqlite"]).
func mcpServersFromToolNames(names []string) []string {
	seen := map[string]bool{}
	var servers []string
	for _, n := range names {
		if !strings.HasPrefix(n, "mcp__") {
			continue
		}
		rest := n[len("mcp__"):]
		idx := strings.Index(rest, "__")
		if idx <= 0 {
			continue
		}
		server := rest[:idx]
		if !seen[server] {
			seen[server] = true
			servers = append(servers, server)
		}
	}
	sort.Strings(servers)
	return servers
}

// staticSectionsBlock renders everything in the right pane above the todos
// section: tokens, session, mcp, background, recent. Returns the rendered
// block (with all internal newlines) and the row count it occupies. Both
// renderRightPane and the hit-test helpers go through this so layout and row
// math can never drift apart.
func (m Model) staticSectionsBlock(contentWidth int) (string, int) {
	if contentWidth <= 0 {
		contentWidth = 1
	}

	var b strings.Builder

	// tokens (always shown). Sparkline + count under a badge header.
	b.WriteString(sectionHeader("tokens", contentWidth) + "\n")
	var tokensLine strings.Builder
	// A sparkline needs a few points before it shows a trend.
	if len(m.tokenSamples) >= minSparkSamples {
		tokensLine.WriteString(WelcomeStyle.Render(Sparkline(m.tokenSamples, 8)) + " ")
	}
	tokensLine.WriteString(formatTokens(m.lastInputTokens))
	b.WriteString(tokensLine.String() + "\n\n")

	// worker: hostname + OS · arch as plain text
	if m.connectedAddr != "" || m.nodePlatform != "" {
		b.WriteString(sectionHeader("worker", contentWidth) + "\n")
		if m.connectedAddr != "" {
			b.WriteString(truncate(m.connectedAddr, contentWidth) + "\n")
		}
		var parts []string
		if m.nodePlatform != "" {
			parts = append(parts, prettyOSName(m.nodePlatform))
		}
		if m.nodeArch != "" {
			parts = append(parts, m.nodeArch)
		}
		if len(parts) > 0 {
			b.WriteString(FooterMeta.Render(truncate(strings.Join(parts, " · "), contentWidth)) + "\n")
		}
		b.WriteString("\n")
	}

	// session: id + model · msg count as plain text
	if m.Session != nil {
		b.WriteString(sectionHeader("session", contentWidth) + "\n")
		idShort := m.Session.ID
		if len(idShort) > 8 {
			idShort = idShort[:8]
		}
		b.WriteString(truncate(idShort, contentWidth) + "\n")
		var meta []string
		if m.modelLabel != "" {
			meta = append(meta, m.modelLabel)
		}
		if m.Session.MessageCount > 0 {
			meta = append(meta, fmt.Sprintf("%dm", m.Session.MessageCount))
		}
		if len(meta) > 0 {
			b.WriteString(FooterMeta.Render(truncate(strings.Join(meta, " · "), contentWidth)) + "\n")
		}
		b.WriteString("\n")
	}

	// agent: model, mode, thinking, perms — placed under session. Conditional
	// so an empty/zero Model doesn't render a bare "agent" header.
	var modeLabel string
	if m.chatMode != "" {
		_, modeLabel, _ = ModeInfo(m.chatMode)
	}
	var agentBits []string
	if m.thinkingDisplay {
		if budget := m.Prefs.ThinkingBudget; budget > 0 {
			agentBits = append(agentBits, "thinking "+formatThinkingBudget(budget))
		} else {
			agentBits = append(agentBits, "thinking")
		}
	}
	if perm := m.Prefs.PermissionsMode; perm != "" {
		agentBits = append(agentBits, perm+" perms")
	}
	if m.modelLabel != "" || modeLabel != "" || len(agentBits) > 0 {
		b.WriteString(sectionHeader("agent", contentWidth) + "\n")
		if m.modelLabel != "" {
			b.WriteString(truncate(m.modelLabel, contentWidth) + "\n")
		}
		if modeLabel != "" {
			b.WriteString(FooterMeta.Render(modeLabel+" mode") + "\n")
		}
		if len(agentBits) > 0 {
			b.WriteString(FooterMeta.Render(truncate(strings.Join(agentBits, " · "), contentWidth)) + "\n")
		}
		b.WriteString("\n")
	}

	// turn stats (only after at least one completed turn)
	if m.totalTurns > 0 {
		b.WriteString(sectionHeader("turn stats", contentWidth) + "\n")
		dur := m.lastTurnDuration.Round(100 * time.Millisecond)
		if m.lastTurnTokens > 0 {
			b.WriteString(truncate(fmt.Sprintf("last %s · %s", dur, formatTokens(m.lastTurnTokens)), contentWidth) + "\n")
		} else {
			b.WriteString(truncate("last "+dur.String(), contentWidth) + "\n")
		}
		avg := m.totalTurnDuration / time.Duration(m.totalTurns)
		avg = avg.Round(100 * time.Millisecond)
		b.WriteString(FooterMeta.Render(truncate("avg  "+avg.String(), contentWidth)) + "\n")
		b.WriteString(FooterMeta.Render(fmt.Sprintf("turns %d", m.totalTurns)) + "\n")
		b.WriteString("\n")
	}

	// mcp servers, one per line
	if servers := mcpServersFromToolNames(m.mcpToolNames); len(servers) > 0 {
		b.WriteString(sectionHeader("mcp", contentWidth) + "\n")
		for _, s := range servers {
			b.WriteString(truncate(s, contentWidth) + "\n")
		}
		b.WriteString("\n")
	}

	// background jobs: leading ● for running, plain text
	if len(m.bgRunningJobs) > 0 {
		b.WriteString(sectionHeader("background", contentWidth) + "\n")
		for _, j := range m.bgRunningJobs {
			label := j.Command
			if label == "" {
				label = j.ID
			}
			marker := ""
			if j.Running {
				marker = AsstIconStyle.Render("● ")
			}
			b.WriteString(marker + truncate(label, contentWidth-lipgloss.Width(marker)) + "\n")
		}
		b.WriteString("\n")
	}

	// recent tools (newest first), one per line
	if len(m.recentTools) > 0 {
		b.WriteString(sectionHeader("recent", contentWidth) + "\n")
		for _, t := range reversedStrings(m.recentTools) {
			b.WriteString(FooterMeta.Render(truncate(t, contentWidth)) + "\n")
		}
		b.WriteString("\n")
	}

	s := b.String()
	return s, strings.Count(s, "\n")
}

// rightPaneRowAfterStaticSections returns the row index where the todos section
// begins. Always derived from the rendered static-sections block so wrap
// behavior in any chip row is accounted for.
func (m Model) rightPaneRowAfterStaticSections() int {
	w := rightPaneNarrowWidth
	if m.rightPaneState == rightPaneWide {
		w = rightPaneWideWidth
	}
	_, rows := m.staticSectionsBlock(w - 4)
	return 2 + rows // 2 = "Activity" title row + blank
}

// renderRightPane builds the contents of the right pane.
// Real content (activity, files, todos, tokens) is added in Phase D.
func (m Model) renderRightPane(width, height int) string {
	if width == 0 {
		return ""
	}
	contentWidth := width - 4
	innerHeight := height - 2 // border top + bottom

	var b strings.Builder
	b.WriteString(PaneTitleStyle.Render("Activity"))
	b.WriteString("\n\n")

	// Stable sections (tokens, session, mcp, background, recent) — rendered
	// via staticSectionsBlock so hit-test row math derives from the same
	// rendering pass.
	block, _ := m.staticSectionsBlock(contentWidth)
	b.WriteString(block)

	// Section: todos.
	if len(m.todosCache) > 0 {
		b.WriteString(sectionHeader("todos", contentWidth) + "\n")
		for _, td := range m.todosCache {
			var marker string
			switch td.Status {
			case "completed":
				marker = ToolResultStyle.Render("[x] ")
			case "in_progress":
				marker = WelcomeStyle.Render("[~] ")
			default:
				marker = FooterMeta.Render("[ ] ")
			}
			b.WriteString(marker + truncate(td.Title, contentWidth-4) + "\n")
		}
		b.WriteString("\n")
	}

	// Section: files changed this turn.
	if len(m.turnFilesChanged) > 0 {
		b.WriteString(sectionHeader("files", contentWidth) + "\n")
		paths := make([]string, 0, len(m.turnFilesChanged))
		for p := range m.turnFilesChanged {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			status := m.turnFilesChanged[p]
			if status == "" {
				status = "M"
			}
			marker := ToolResultStyle.Render(status + " ")
			b.WriteString(marker + truncate(p, contentWidth-3) + "\n")
		}
		b.WriteString("\n")
	}

	top := b.String()
	bottom := m.bottomPinnedBlock(contentWidth)

	// Pad the empty middle so the bottom block anchors to the bottom border.
	pad := innerHeight - countRows(top) - countRows(bottom)
	if pad < 1 {
		pad = 1
	}
	combined := top + strings.Repeat("\n", pad) + bottom

	return PaneBorderStyle.Width(width - 2).Height(height - 2).Render(combined)
}

// countRows returns the number of terminal rows occupied by s. Counts
// newlines and adds 1 if the string doesn't end with one (since trailing
// content without a newline still occupies a row).
func countRows(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// bottomPinnedBlock renders the content anchored to the bottom of the
// activity pane. Just a muted HH:MM wall clock — agent and turn stats live
// in the static top block now.
func (m Model) bottomPinnedBlock(_ int) string {
	return FooterMeta.Render(time.Now().Format("15:04"))
}

// rightPaneFileHitTest maps a mouse Y to the file row hit in the right pane.
// Returns the path or empty string. Walks the new vertical order:
// title+blank, tokens+blank, optional new info sections, todos block, then files block.
func (m Model) rightPaneFileHitTest(y int) string {
	row := m.rightPaneRowAfterStaticSections()
	if len(m.todosCache) > 0 {
		row++                        // "todos" header
		row += len(m.todosCache) + 1 // N todo rows + trailing blank
	}
	if len(m.turnFilesChanged) == 0 {
		return ""
	}
	row++ // "files" header
	paths := make([]string, 0, len(m.turnFilesChanged))
	for p := range m.turnFilesChanged {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if y == row {
			return p
		}
		row++
	}
	return ""
}

// prettyOSName maps a runtime.GOOS value to a human-readable label. Unknown
// values are returned with their first letter uppercased.
func prettyOSName(goos string) string {
	switch goos {
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	case "freebsd":
		return "FreeBSD"
	case "openbsd":
		return "OpenBSD"
	case "netbsd":
		return "NetBSD"
	default:
		if goos == "" {
			return ""
		}
		return strings.ToUpper(goos[:1]) + goos[1:]
	}
}

// truncate cuts s to maxLen with an ellipsis if needed.
func truncate(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

// formatTokens renders an integer token count compactly: 12453 -> "12.4k".
func formatTokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}
