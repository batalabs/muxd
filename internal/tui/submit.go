// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/docread"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/tools"
)

const maxAttachedTextBytes = 512 * 1024

func stagePendingAttachments(d *daemon.DaemonClient, sessionID, cwd string, paths []string) ([]string, error) {
	if d == nil || len(paths) == 0 {
		return nil, nil
	}
	remoteDir := filepath.Join(".muxd", "attachments", sessionID)
	usedNames := map[string]bool{}
	var refs []string
	for _, raw := range paths {
		localPath := resolveAttachPath(raw, cwd)
		if localPath == "" {
			continue
		}
		info, err := os.Stat(localPath)
		if err != nil {
			return nil, fmt.Errorf("attachment not found: %s", localPath)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("cannot attach a directory: %s", localPath)
		}
		data, err := os.ReadFile(localPath)
		if err != nil {
			return nil, fmt.Errorf("reading attachment %s: %w", filepath.Base(localPath), err)
		}
		if len(data) > 25*1024*1024 {
			return nil, fmt.Errorf("attachment too large (max 25MB): %s", filepath.Base(localPath))
		}
		base := filepath.Base(localPath)
		name := base
		if usedNames[name] {
			ext := filepath.Ext(base)
			stem := strings.TrimSuffix(base, ext)
			for i := 1; ; i++ {
				candidate := fmt.Sprintf("%s-%d%s", stem, i, ext)
				if !usedNames[candidate] {
					name = candidate
					break
				}
			}
		}
		usedNames[name] = true
		remotePath, err := d.UploadRemoteFile(remoteDir, name, data)
		if err != nil {
			return nil, fmt.Errorf("uploading attachment %s: %w", name, err)
		}
		refs = append(refs, fmt.Sprintf("%s -> %s", name, remotePath))
	}
	return refs, nil
}

func resolveAttachPath(path, cwd string) string {
	path = strings.TrimSpace(path)
	path = strings.Trim(path, "\"'")
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

func readTextAttachment(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if len(data) > maxAttachedTextBytes {
		data = data[:maxAttachedTextBytes]
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("file appears binary: %s", filepath.Base(path))
	}
	text := string(data)
	if !utf8.ValidString(text) {
		return "", fmt.Errorf("file is not valid UTF-8: %s", filepath.Base(path))
	}
	return text, nil
}

// submit sends the user's message or handles a slash command.
func (m Model) submit(trimmed string) (tea.Model, tea.Cmd) {
	if strings.HasPrefix(trimmed, "/") {
		return m.handleSlashCommand(trimmed)
	}
	return m.submitToAgent(trimmed)
}

// submitToAgent sends a message to the agent (bypasses slash command check).
func (m Model) submitToAgent(trimmed string) (tea.Model, tea.Cmd) {
	// Queue the message if the agent is currently running.
	if m.turnActive {
		m.pendingQueue = append(m.pendingQueue, trimmed)
		m.setInput("")
		notice := fmt.Sprintf("Queued (%d pending)", len(m.pendingQueue))
		return m, PrintToScrollback(WelcomeStyle.Render(notice))
	}

	// Guard against nil Session. In hub mode the user must pick a node before
	// a session exists (Init schedules openNodePicker when Session == nil);
	// submitting before that point would nil-deref on m.Session.ID below.
	if m.Session == nil {
		return m, PrintToScrollback(m.renderError(m.noSessionText()))
	}

	// Skip model/API key checks when connected to a remote daemon (it has its own config)
	isRemote := m.hubBaseURL != "" || m.Store == nil
	if !isRemote {
		// Require model selection before chatting
		if m.Prefs.Model == "" {
			return m, PrintToScrollback(m.renderError("No model selected. Use /config set model <name> (e.g. /config set model claude-sonnet)"))
		}

		// Check for API key before sending to the daemon
		provName := ""
		if m.Provider != nil {
			provName = m.Provider.Name()
		}
		if provName != "ollama" && provName != "" {
			// Re-resolve from prefs in case the key was set after startup
			if key, err := config.LoadProviderAPIKey(m.Prefs, provName); err == nil {
				m.APIKey = key
			}
			if m.APIKey == "" {
				hint := fmt.Sprintf("No API key set. Use /config set %s.api_key <key>", provName)
				return m, PrintToScrollback(m.renderError(hint))
			}
		} else if m.APIKey == "" && provName == "" {
			hint := "No API key set. Use /config set your_provider.api_key <key>"
			return m, PrintToScrollback(m.renderError(hint))
		}
	}

	cwd, _ := os.Getwd()
	// typed is what the user wrote. It is echoed and kept in history; the
	// worker gets the expanded text with @file contents inlined.
	typed := trimmed
	remainingText := trimmed
	var imgPaths, docPaths []string
	if !m.preparedDraft {
		// Images and documents are found in the typed text only, so paths
		// that merely appear inside an inlined file are never attached, and
		// @image.png attaches the image instead of inlining its bytes.
		withMedia := unwrapMediaRefs(typed)
		imgPaths, remainingText = tools.ExtractImagePaths(withMedia)
		docPaths, remainingText = tools.ExtractDocPaths(remainingText)
		remainingText = ExpandAtReferences(remainingText, cwd)
		trimmed = ExpandAtReferences(typed, cwd)
		for _, docPath := range docPaths {
			text, err := docread.Extract(docPath)
			if err != nil {
				continue
			}
			header := fmt.Sprintf("[Document: %s]\n", filepath.Base(docPath))
			remainingText = header + text + "\n\n" + remainingText
		}
	}

	// Stage queued /attach files on daemon host instead of inlining full file text.
	remoteRefs, err := stagePendingAttachments(m.Daemon, m.Session.ID, cwd, m.pendingAttachments)
	if err != nil {
		return m, PrintToScrollback(m.renderError(err.Error()))
	}
	if len(remoteRefs) > 0 {
		remainingText = "[Attached files on worker]\n- " + strings.Join(remoteRefs, "\n- ") + "\n\n" + remainingText
	}

	// Inline image/doc paths only when explicitly referenced in the input.
	attachmentPaths := append([]string{}, imgPaths...)
	attachmentPaths = append(attachmentPaths, docPaths...)

	seenAttach := make(map[string]bool, len(attachmentPaths))
	uniqAttach := make([]string, 0, len(attachmentPaths))
	for _, p := range attachmentPaths {
		rp := resolveAttachPath(p, cwd)
		if rp == "" || seenAttach[rp] {
			continue
		}
		seenAttach[rp] = true
		uniqAttach = append(uniqAttach, rp)
	}
	var userMsg domain.TranscriptMessage
	var images []daemon.SubmitImage

	if len(uniqAttach) > 0 {
		var blocks []domain.ContentBlock
		for _, path := range uniqAttach {
			mediaType := tools.MediaTypeFromExt(path)
			if mediaType == "" && docread.CanExtract(filepath.Ext(path)) {
				text, err := docread.Extract(path)
				if err != nil {
					return m, PrintToScrollback(m.renderError(fmt.Sprintf("Failed to read document %s: %v", filepath.Base(path), err)))
				}
				header := fmt.Sprintf("[Document: %s]\n", filepath.Base(path))
				remainingText = header + text + "\n\n" + remainingText
				continue
			}
			if mediaType == "" {
				text, err := readTextAttachment(path)
				if err != nil {
					return m, PrintToScrollback(m.renderError(fmt.Sprintf("Failed to attach file %s: %v", filepath.Base(path), err)))
				}
				header := fmt.Sprintf("[File: %s]\n", filepath.Base(path))
				remainingText = header + text + "\n\n" + remainingText
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return m, PrintToScrollback(m.renderError(fmt.Sprintf("Failed to read image: %v", err)))
			}
			if len(data) > 20*1024*1024 {
				return m, PrintToScrollback(m.renderError(fmt.Sprintf("Image too large (max 20MB): %s", filepath.Base(path))))
			}
			b64 := base64.StdEncoding.EncodeToString(data)
			blocks = append(blocks, domain.ContentBlock{
				Type:       "image",
				MediaType:  mediaType,
				Base64Data: b64,
				ImagePath:  filepath.Base(path),
			})
			images = append(images, daemon.SubmitImage{
				Path:      filepath.Base(path),
				MediaType: mediaType,
				Data:      b64,
			})
		}
		if len(images) > 0 && remainingText != "" {
			blocks = append(blocks, domain.ContentBlock{Type: "text", Text: remainingText})
		}
		if len(images) > 0 {
			userMsg = domain.TranscriptMessage{Role: "user", Blocks: blocks}
			if remainingText != "" {
				userMsg.Content = remainingText
			}
		} else {
			userMsg = domain.TranscriptMessage{Role: "user", Content: remainingText}
		}
	} else {
		userMsg = domain.TranscriptMessage{Role: "user", Content: trimmed}
	}

	m.messages = append(m.messages, userMsg)
	m.history = append(m.history, typed)
	m.historyIdx = -1
	m.historyDraft = ""
	m.setInput("")
	m.turnActive = true
	// A pipeline left live by a canceled turn must not claim this turn's block.
	m.pipelineActive, m.pipelineResults, m.pipelineDeps = false, nil, nil
	m.streaming = false
	m.streamBuf = ""
	m.streamFlushedLen = 0
	m.turnToolCount = 0
	m.turnFilesChanged = nil
	// If the previous turn's todos are all completed, drop them so the activity
	// pane starts fresh for this chat. A partially-done list survives — the
	// user may still be working through it across multiple messages.
	if allTodosCompleted(m.todosCache) {
		m.todosCache = nil
	}
	m.turnStartTime = time.Now()
	m.turnTokenBase = m.outputTokens
	m.suggestion = ""
	m.suggestGen++
	m = m.endToolGroup()
	m.turnCurrentTool = ""
	m.toolStartTime = time.Time{}
	m.appendRuntimeLog("submit: " + summarizeForLog(trimmed))

	submitText := trimmed
	if len(images) > 0 {
		submitText = remainingText
	}

	m.lastSubmitText = submitText
	m.lastSubmitImages = images
	m.pendingAttachments = nil

	cmds := []tea.Cmd{
		PrintMessageToScrollback(echoMessage(userMsg, typed), m.chatWidth()),
		StreamViaDaemon(m.Daemon, m.Session.ID, submitText, images, string(m.chatMode)),
		m.startThinkTick(),
	}
	return m, tea.Batch(cmds...)
}

// ---------------------------------------------------------------------------
// Daemon streaming
// ---------------------------------------------------------------------------

// StreamViaDaemon sends a message to the daemon via HTTP SSE and dispatches
// events to the TUI via Prog.Send().
// The mode parameter controls which tools are available: "code", "ask", or "architect".
func StreamViaDaemon(d *daemon.DaemonClient, sessionID, text string, images []daemon.SubmitImage, mode string) tea.Cmd {
	return func() tea.Msg {
		if d == nil {
			return StreamDoneMsg{Err: fmt.Errorf("no worker connection")}
		}
		err := d.Submit(sessionID, text, images, mode, func(evt daemon.SSEEvent) {
			if Prog == nil {
				return
			}
			switch evt.Type {
			case "thinking_delta":
				Prog.Send(ThinkingDeltaMsg{Text: evt.ThinkingDeltaText})
			case "delta":
				Prog.Send(StreamDeltaMsg{Text: evt.DeltaText})
			case "tool_start":
				Prog.Send(ToolStatusMsg{Name: evt.ToolName, Status: "running", Input: evt.ToolInput})
			case "tool_done":
				Prog.Send(ToolResultMsg{Name: evt.ToolName, Result: evt.ToolResult, IsError: evt.ToolIsError})
			case "stream_done":
				Prog.Send(StreamDoneMsg{
					InputTokens:              evt.InputTokens,
					OutputTokens:             evt.OutputTokens,
					CacheCreationInputTokens: evt.CacheCreationInputTokens,
					CacheReadInputTokens:     evt.CacheReadInputTokens,
					StopReason:               evt.StopReason,
				})
			case "ask_user":
				Prog.Send(AskUserMsg{Prompt: evt.AskPrompt, AskID: evt.AskID})
			case "turn_done":
				Prog.Send(TurnDoneMsg{StopReason: evt.StopReason})
			case "retrying":
				Prog.Send(RetryingMsg{
					Attempt: evt.RetryAttempt,
					WaitMs:  evt.RetryWaitMs,
					Message: evt.RetryMessage,
				})
			case "error":
				if evt.ProviderError != nil {
					Prog.Send(StreamDoneMsg{Err: evt.ProviderError})
				} else {
					Prog.Send(StreamDoneMsg{Err: fmt.Errorf("%s", evt.ErrorMsg)})
				}
			case "compacted":
				Prog.Send(CompactedMsg{ModelUsed: evt.ModelUsed})
			case "titled":
				Prog.Send(TitledMsg{Title: evt.Title, Tags: evt.Tags, ModelUsed: evt.ModelUsed})
			case "pipeline_progress":
				Prog.Send(pipelineProgressMsg(evt.Pipeline))
			}
		})
		if err != nil {
			return StreamDoneMsg{Err: err}
		}
		return nil
	}
}

// ConsultCmd sends a consult request to the daemon and returns a ConsultResponseMsg.
func ConsultCmd(d *daemon.DaemonClient, sessionID, question string) tea.Cmd {
	return func() tea.Msg {
		if d == nil {
			return ConsultResponseMsg{Model: "", Text: "No worker connection."}
		}
		model, response, err := d.Consult(sessionID, question)
		if err != nil {
			return ConsultResponseMsg{Model: "", Text: "Consult error: " + err.Error()}
		}
		return ConsultResponseMsg{Model: model, Text: response}
	}
}
