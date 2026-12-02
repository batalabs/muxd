// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"path/filepath"
	"strings"

	"github.com/batalabs/muxd/internal/docread"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/tools"
)

// unwrapMediaRefs turns @references to images and documents into plain
// paths, so they are attached (an image) or extracted (a document) instead
// of being inlined as raw bytes. Other @references are left for
// ExpandAtReferences. "me@example.com" is not a reference.
func unwrapMediaRefs(text string) string {
	return atRefRe.ReplaceAllStringFunc(text, func(match string) string {
		ref := strings.TrimPrefix(match, "@")
		if tools.MediaTypeFromExt(ref) != "" || docread.CanExtract(filepath.Ext(ref)) {
			return ref
		}
		return match
	})
}

// echoMessage is the copy of a sent message shown in the transcript: what
// the user typed, not the @file contents inlined for the worker. Image
// blocks are kept.
func echoMessage(sent domain.TranscriptMessage, typed string) domain.TranscriptMessage {
	echo := sent
	echo.Content = typed
	if len(sent.Blocks) == 0 {
		return echo
	}
	echo.Blocks = make([]domain.ContentBlock, 0, len(sent.Blocks))
	for _, b := range sent.Blocks {
		if b.Type == "text" {
			b.Text = typed
		}
		echo.Blocks = append(echo.Blocks, b)
	}
	return echo
}
