// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
)

// Collapsed previews: rows of command output and diff shown per call.
const (
	runPreviewRows  = 3
	runExpandedRows = 40
	diffPreviewRows = 12
	diffExpandedMax = 400
)

// exploreChildren lists what was looked at, one line per action, merging
// consecutive reads ("Read a.go, b.go"). Expanded, each line is followed by
// the call's result summary.
func (g toolGroup) exploreChildren(width int) ([]string, bool) {
	var out []string
	for i := 0; i < len(g.calls); i++ {
		c := g.calls[i]
		if c.name == "file_read" && !g.expanded && !c.isError {
			paths := []string{displayPath(strArg(c.input, "path"))}
			for i+1 < len(g.calls) && g.calls[i+1].name == "file_read" && !g.calls[i+1].isError {
				i++
				paths = append(paths, displayPath(strArg(g.calls[i].input, "path")))
			}
			out = append(out, verb("Read")+" "+textStyle.Render(truncateRunes(strings.Join(paths, ", "), width-5)))
			continue
		}
		out = append(out, exploreLine(c, width))
		if g.expanded || c.isError {
			for _, l := range toolResultLines(c.name, c.result, c.isError, width-2) {
				out = append(out, "  "+l)
			}
		}
	}
	return out, !g.expanded
}

// exploreLine is "Verb target" for one look-around call.
func exploreLine(c toolCall, width int) string {
	var v, target string
	switch c.name {
	case "file_read":
		v, target = "Read", displayPath(strArg(c.input, "path"))
	case "grep":
		v, target = "Search", strArg(c.input, "pattern")
		if p := strArg(c.input, "path"); p != "" {
			target += " in " + displayPath(p)
		}
	case "glob":
		v, target = "Find", strArg(c.input, "pattern")
	case "list_files":
		v, target = "List", displayPath(strArg(c.input, "path"))
		if target == "" {
			target = "."
		}
	case "web_search":
		v, target = "Searched the web for", strArg(c.input, "query")
	case "web_fetch":
		v, target = "Fetch", strArg(c.input, "url")
	default:
		v, target = toolDisplayName(c.name), toolArgs(c.name, c.input)
	}
	room := width - len(v) - 1
	return verb(v) + " " + textStyle.Render(truncateRunes(oneLine(target), max(room, 8)))
}

// editChildren names each edited file with its +/- counts, followed by the
// diff, which is shown in full only when expanded.
func (g toolGroup) editChildren(width int) ([]string, bool) {
	var out []string
	hidden := false
	for _, c := range g.calls {
		path := displayPath(strArg(c.input, "path"))
		if c.isError {
			out = append(out, textStyle.Render(path))
			for _, l := range toolResultLines(c.name, c.result, true, width-2) {
				out = append(out, "  "+l)
			}
			continue
		}
		output, diffText := splitToolDiff(c.result)
		rows := parseUnifiedDiff(diffText)
		added, removed := diffStats(rows)
		line := textStyle.Render(truncateRunes(path, width-16))
		if diffText != "" {
			line += " " + okStyle.Render(fmt.Sprintf("+%d", added)) + " " + badStyle.Render(fmt.Sprintf("-%d", removed))
		} else if s := firstLine(strings.TrimSpace(output)); s != "" && path == "" {
			line = mutedStyle.Render(truncateRunes(s, width))
		}
		out = append(out, line)
		limit := diffPreviewRows
		if g.expanded {
			limit = diffExpandedMax
		}
		if len(rows) > limit {
			hidden = true
		}
		out = append(out, renderDiffRowsLimit(rows, width, limit)...)
	}
	return out, hidden && !g.expanded
}

// runChildren shows each command and the first lines of its output.
func (g toolGroup) runChildren(width int) ([]string, bool) {
	var out []string
	hidden := false
	for _, c := range g.calls {
		cmd := oneLine(strArg(c.input, "command"))
		out = append(out, textStyle.Render(truncateRunes(cmd, width)))
		output, _ := splitToolDiff(c.result)
		if c.isError {
			for _, l := range errorResultLines(strings.ReplaceAll(output, "\r", ""), width-2) {
				out = append(out, "  "+l)
			}
			continue
		}
		rows := runPreviewRows
		if g.expanded {
			rows = runExpandedRows
		}
		preview := previewLinesN(strings.TrimRight(strings.ReplaceAll(output, "\r", ""), "\n"), "(no output)", width-2, rows)
		if len(preview) > rows {
			hidden = true
		}
		for _, l := range preview {
			out = append(out, "  "+l)
		}
	}
	return out, hidden && !g.expanded
}

func strArg(input map[string]any, key string) string {
	v, _ := input[key].(string)
	return strings.TrimSpace(v)
}
