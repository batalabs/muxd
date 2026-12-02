// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

// RenderBlockFunc re-renders a raw block at a given width.
// If nil, blocks are stored and replayed as-is (no reflow).
type RenderBlockFunc func(raw any, width int) string

// viewBlock stores a rendered block and its raw source for re-rendering.
type viewBlock struct {
	raw      any    // original data (TranscriptMessage, string, etc.)
	rendered string // current rendering
}

// ChatViewport wraps a bubbles viewport for the scrollable chat area.
type ChatViewport struct {
	vp           viewport.Model
	blocks       []viewBlock
	renderBlock  RenderBlockFunc
	ready        bool
	userScrolled bool
	// lines is the rendered content split into lines, for text selection.
	lines []string
}

func (cv *ChatViewport) Init(width, height int) {
	if height < 1 {
		height = 1
	}
	cv.vp = viewport.New(width, height)
	cv.vp.MouseWheelEnabled = true
	cv.vp.MouseWheelDelta = 3
	cv.ready = true
}

func (cv *ChatViewport) SetSize(width, height int) {
	if height < 1 {
		height = 1
	}
	oldWidth := cv.vp.Width
	cv.vp.Width = width
	cv.vp.Height = height

	// Re-render all blocks at the new width if width changed.
	if oldWidth != width && len(cv.blocks) > 0 && cv.renderBlock != nil {
		for i := range cv.blocks {
			cv.blocks[i].rendered = alignGutter(cv.renderBlock(cv.blocks[i].raw, width), width)
		}
		cv.rebuildContent()
	} else if len(cv.blocks) > 0 {
		// Just re-set content for height change.
		cv.rebuildContent()
	}
}

// AppendRaw adds a block with its raw source for re-rendering on resize.
func (cv *ChatViewport) AppendRaw(raw any, rendered string) {
	cv.blocks = append(cv.blocks, viewBlock{raw: raw, rendered: alignGutter(rendered, cv.vp.Width)})
	cv.rebuildContent()
}

// Append adds pre-rendered text (no re-render on resize, just replayed as-is).
func (cv *ChatViewport) Append(text string) {
	cv.AppendRaw(text, text)
}

func (cv *ChatViewport) rebuildContent() {
	var parts []string
	for _, b := range cv.blocks {
		parts = append(parts, b.rendered)
	}
	content := strings.Join(parts, "\n\n")

	yOffset := cv.vp.YOffset
	cv.vp.SetContent(content)
	cv.lines = strings.Split(content, "\n")

	if cv.userScrolled {
		cv.vp.SetYOffset(yOffset)
	} else {
		cv.vp.GotoBottom()
	}
}

func (cv *ChatViewport) View() string {
	if !cv.ready {
		return ""
	}
	return cv.vp.View()
}

func (cv *ChatViewport) Update(msg tea.Msg) (*ChatViewport, tea.Cmd) {
	var cmd tea.Cmd
	cv.vp, cmd = cv.vp.Update(msg)
	// Mark as user-scrolled if they moved away from bottom.
	cv.userScrolled = !cv.vp.AtBottom()
	return cv, cmd
}

func (cv *ChatViewport) ScrollToBottom() {
	cv.vp.GotoBottom()
	cv.userScrolled = false
}

func (cv *ChatViewport) IsAtBottom() bool {
	if !cv.ready {
		return true
	}
	return cv.vp.AtBottom()
}

func (cv *ChatViewport) Clear() {
	cv.blocks = nil
	cv.lines = nil
	cv.userScrolled = false
	cv.vp.SetContent("")
}

// ReplaceBlock replaces the block at the given index. Returns false if index is invalid.
func (cv *ChatViewport) ReplaceBlock(index int, text string) bool {
	if index < 0 || index >= len(cv.blocks) {
		return false
	}
	cv.blocks[index] = viewBlock{raw: text, rendered: alignGutter(text, cv.vp.Width)}
	cv.rebuildContent()
	return true
}

// ReplaceRaw replaces the block at index with a raw source and its rendering,
// so the block can be re-rendered on resize. Returns false if index is invalid.
func (cv *ChatViewport) ReplaceRaw(index int, raw any, rendered string) bool {
	if index < 0 || index >= len(cv.blocks) {
		return false
	}
	cv.blocks[index] = viewBlock{raw: raw, rendered: alignGutter(rendered, cv.vp.Width)}
	cv.rebuildContent()
	return true
}

// BlockCount returns the number of blocks in the viewport.
func (cv *ChatViewport) BlockCount() int {
	return len(cv.blocks)
}

// ScrollToBlock scrolls the viewport so that the block at the given index is
// near the top of the visible area.
func (cv *ChatViewport) ScrollToBlock(idx int) {
	if idx < 0 || idx >= len(cv.blocks) {
		return
	}
	// Sum lines of all blocks before idx, plus 2 newlines per block separator.
	offset := 0
	for i := 0; i < idx; i++ {
		offset += strings.Count(cv.blocks[i].rendered, "\n") + 2
	}
	cv.vp.SetYOffset(offset)
	cv.userScrolled = true
}
