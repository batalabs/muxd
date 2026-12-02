// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

type localTransferEntry struct {
	Name  string
	Path  string
	IsDir bool
}

type LocalTransferPicker struct {
	active          bool
	path            string
	entries         []localTransferEntry
	idx             int
	loading         bool
	loadingLabel    string
	loadingFrame    int
	transferMode    bool
	transferDone    bool
	transferTo      string
	transferWant    int
	transferGot     []string
	transferErrs    []string
	transferBytes   int64
	transferElapsed time.Duration
	transferStarted time.Time
	transferCurrent string
	transferDoneN   int
	transferFailedN int
	selected        map[string]bool // full local path -> selected for upload
	top             int             // scroll offset
}

type localTransferFilesMsg struct {
	path    string
	entries []localTransferEntry
	err     error
}

type localFilesUploadedMsg struct {
	remotePaths []string
	errs        []string
	totalBytes  int64
	elapsed     time.Duration
}

type localTransferProgressMsg struct {
	currentFile string
	done        int
	total       int
	failed      int
	totalBytes  int64
	elapsed     time.Duration
}

func NewLocalTransferPicker(path string) *LocalTransferPicker {
	if path == "" {
		path = "."
	}
	return &LocalTransferPicker{
		active:   true,
		path:     path,
		selected: map[string]bool{},
	}
}

func (p *LocalTransferPicker) IsActive() bool { return p != nil && p.active }
func (p *LocalTransferPicker) Dismiss()       { p.active = false }

func (p *LocalTransferPicker) View(width, height int) string {
	if p.transferMode {
		return p.renderTransferView()
	}
	var b strings.Builder
	b.WriteString(FooterHead.Render("Local Files (Upload to Worker)"))
	b.WriteString("\n")
	b.WriteString(FooterMeta.Render("  ↑↓ navigate  Space toggle  Enter open dir  T transfer/upload  Backspace parent  C/Esc close"))
	b.WriteString("\n")
	b.WriteString(FooterMeta.Render("  Path: " + p.path))
	if n := len(p.selected); n > 0 {
		b.WriteString("\n")
		b.WriteString(FooterMeta.Render(fmt.Sprintf("  %d selected", n)))
	}
	b.WriteString("\n\n")
	if p.loading {
		label := strings.TrimSpace(p.loadingLabel)
		if label == "" {
			label = "Loading"
		}
		frame := bgSpinFrames[p.loadingFrame%len(bgSpinFrames)]
		b.WriteString(FooterMeta.Render(fmt.Sprintf("  %s... %s", label, frame)))
		return b.String()
	}
	if len(p.entries) == 0 {
		b.WriteString(FooterMeta.Render("  (empty directory)"))
		return b.String()
	}

	visible := max(8, height-14)
	if p.idx < p.top {
		p.top = p.idx
	}
	if p.idx >= p.top+visible {
		p.top = p.idx - visible + 1
	}
	if p.top < 0 {
		p.top = 0
	}
	end := min(len(p.entries), p.top+visible)
	for i := p.top; i < end; i++ {
		e := p.entries[i]
		prefix := "  "
		if i == p.idx {
			prefix = "> "
		}
		mark := " "
		if p.selected[e.Path] {
			mark = "x"
		}
		label := e.Name
		if e.IsDir {
			label += "/"
		}
		line := fmt.Sprintf("%s[%s] %s", prefix, mark, label)
		if i == p.idx {
			b.WriteString(CompletionSelStyle.Render(line))
		} else {
			b.WriteString(FooterMeta.Render(line))
		}
		b.WriteString("\n")
	}
	if end < len(p.entries) {
		b.WriteString(FooterMeta.Render(fmt.Sprintf("  ... %d more", len(p.entries)-end)))
		b.WriteString("\n")
	}
	return b.String()
}

func (p *LocalTransferPicker) renderTransferView() string {
	var b strings.Builder
	b.WriteString(FooterHead.Render("Local -> Remote Transfer"))
	b.WriteString("\n")
	if p.transferDone {
		b.WriteString("  " + TransferBadgeDoneStyle.Render("COMPLETE"))
	} else {
		b.WriteString("  " + TransferBadgeActiveStyle.Render("IN PROGRESS"))
	}
	b.WriteString("\n")
	if !p.transferDone {
		b.WriteString(TransferHintStyle.Render("  Uploading files to the worker. This screen stays visible until done."))
	} else {
		b.WriteString(TransferHintStyle.Render("  Transfer finished. Review stats below, then go back or close."))
	}
	b.WriteString("\n\n")
	b.WriteString(TransferLabelStyle.Render("  Destination"))
	b.WriteString("\n")
	b.WriteString(TransferValueStyle.Render("  " + p.transferTo))
	b.WriteString("\n")
	if p.transferWant > 0 {
		b.WriteString(TransferLabelStyle.Render(fmt.Sprintf("  Requested: %d file(s)", p.transferWant)))
		b.WriteString("\n")
	}
	if !p.transferDone && !p.transferStarted.IsZero() {
		b.WriteString(TransferLabelStyle.Render(fmt.Sprintf("  Elapsed: %s", formatTransferDuration(time.Since(p.transferStarted)))))
		b.WriteString("\n")
	}
	if !p.transferDone && p.transferWant > 0 {
		b.WriteString(TransferLabelStyle.Render(fmt.Sprintf("  Progress: %d/%d", p.transferDoneN, p.transferWant)))
		b.WriteString("\n")
		if p.transferFailedN > 0 {
			b.WriteString(TransferWarnStyle.Render(fmt.Sprintf("  Failed so far: %d", p.transferFailedN)))
			b.WriteString("\n")
		}
		if p.transferCurrent != "" {
			b.WriteString(TransferLabelStyle.Render("  Current: " + p.transferCurrent))
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	if !p.transferDone {
		frame := bgSpinFrames[p.loadingFrame%len(bgSpinFrames)]
		b.WriteString(TransferValueStyle.Render(fmt.Sprintf("  Transferring... %s", frame)))
		b.WriteString("\n")
		b.WriteString(TransferValueStyle.Render(fmt.Sprintf("  Data: %s", formatBytes(int(p.transferBytes)))))
		elapsed := time.Since(p.transferStarted)
		b.WriteString("\n")
		b.WriteString(TransferValueStyle.Render(fmt.Sprintf("  Avg speed: %s", formatTransferSpeed(p.transferBytes, elapsed))))
		b.WriteString("\n\n")
		b.WriteString(TransferHintStyle.Render("  C/Esc close"))
		return b.String()
	}
	b.WriteString(TransferSuccessStyle.Render(fmt.Sprintf("  Uploaded: %d file(s)", len(p.transferGot))))
	if len(p.transferErrs) > 0 {
		b.WriteString("\n")
		b.WriteString(TransferWarnStyle.Render(fmt.Sprintf("  Failed: %d", len(p.transferErrs))))
	}
	b.WriteString("\n\n")
	b.WriteString(TransferLabelStyle.Render("  Transfer Stats"))
	b.WriteString("\n")
	b.WriteString(TransferValueStyle.Render(fmt.Sprintf("  Data: %s", formatBytes(int(p.transferBytes)))))
	b.WriteString("\n")
	b.WriteString(TransferValueStyle.Render(fmt.Sprintf("  Elapsed: %s", formatTransferDuration(p.transferElapsed))))
	b.WriteString("\n")
	b.WriteString(TransferValueStyle.Render(fmt.Sprintf("  Avg speed: %s", formatTransferSpeed(p.transferBytes, p.transferElapsed))))
	if len(p.transferGot) > 0 {
		show := min(3, len(p.transferGot))
		b.WriteString("\n\n")
		b.WriteString(TransferLabelStyle.Render("  Saved Remote Paths"))
		for i := 0; i < show; i++ {
			b.WriteString("\n")
			b.WriteString(FooterMeta.Render("    " + p.transferGot[i]))
		}
		if len(p.transferGot) > show {
			b.WriteString("\n")
			b.WriteString(TransferHintStyle.Render(fmt.Sprintf("    ... %d more", len(p.transferGot)-show)))
		}
	}
	b.WriteString("\n\n")
	b.WriteString(TransferHintStyle.Render("  B back to browser   C/Esc close"))
	return b.String()
}

func loadLocalTransferFilesCmd(path string) tea.Cmd {
	return func() tea.Msg {
		abs, err := filepath.Abs(path)
		if err != nil {
			return localTransferFilesMsg{path: path, err: err}
		}
		des, err := os.ReadDir(abs)
		if err != nil {
			return localTransferFilesMsg{path: abs, err: err}
		}
		entries := make([]localTransferEntry, 0, len(des))
		for _, de := range des {
			name := de.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			entries = append(entries, localTransferEntry{
				Name:  name,
				Path:  filepath.Join(abs, name),
				IsDir: de.IsDir(),
			})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].IsDir != entries[j].IsDir {
				return entries[i].IsDir
			}
			return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
		})
		return localTransferFilesMsg{path: abs, entries: entries}
	}
}

func uploadLocalFilesToRemoteCmd(d *daemon.DaemonClient, localPaths []string, remoteDir string) tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		var remotePaths []string
		var errs []string
		var totalBytes int64
		for _, p := range localPaths {
			data, err := os.ReadFile(p)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p, err))
				if Prog != nil {
					Prog.Send(localTransferProgressMsg{
						currentFile: filepath.Base(p),
						done:        len(remotePaths) + len(errs),
						total:       len(localPaths),
						failed:      len(errs),
						totalBytes:  totalBytes,
						elapsed:     time.Since(start),
					})
				}
				continue
			}
			if len(data) > 25*1024*1024 {
				errs = append(errs, fmt.Sprintf("%s: file too large (max 25MB)", p))
				if Prog != nil {
					Prog.Send(localTransferProgressMsg{
						currentFile: filepath.Base(p),
						done:        len(remotePaths) + len(errs),
						total:       len(localPaths),
						failed:      len(errs),
						totalBytes:  totalBytes,
						elapsed:     time.Since(start),
					})
				}
				continue
			}
			remotePath, err := d.UploadRemoteFile(remoteDir, filepath.Base(p), data)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", p, err))
				if Prog != nil {
					Prog.Send(localTransferProgressMsg{
						currentFile: filepath.Base(p),
						done:        len(remotePaths) + len(errs),
						total:       len(localPaths),
						failed:      len(errs),
						totalBytes:  totalBytes,
						elapsed:     time.Since(start),
					})
				}
				continue
			}
			remotePaths = append(remotePaths, remotePath)
			totalBytes += int64(len(data))
			if Prog != nil {
				Prog.Send(localTransferProgressMsg{
					currentFile: filepath.Base(p),
					done:        len(remotePaths) + len(errs),
					total:       len(localPaths),
					failed:      len(errs),
					totalBytes:  totalBytes,
					elapsed:     time.Since(start),
				})
			}
		}
		return localFilesUploadedMsg{
			remotePaths: remotePaths,
			errs:        errs,
			totalBytes:  totalBytes,
			elapsed:     time.Since(start),
		}
	}
}

func (m Model) handleLocalTransferPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && (msg.Runes[0] == 'c' || msg.Runes[0] == 'C') {
		m.localTransferPicker.Dismiss()
		m.localTransferPicker = nil
		return m, nil
	}
	if msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC {
		m.localTransferPicker.Dismiss()
		m.localTransferPicker = nil
		return m, nil
	}
	if m.localTransferPicker.transferMode {
		if m.localTransferPicker.transferDone && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && (msg.Runes[0] == 'b' || msg.Runes[0] == 'B') {
			m.localTransferPicker.transferMode = false
			m.localTransferPicker.transferDone = false
			m.localTransferPicker.transferTo = ""
			m.localTransferPicker.transferWant = 0
			m.localTransferPicker.transferGot = nil
			m.localTransferPicker.transferErrs = nil
			m.localTransferPicker.transferBytes = 0
			m.localTransferPicker.transferElapsed = 0
			m.localTransferPicker.transferStarted = time.Time{}
			m.localTransferPicker.transferCurrent = ""
			m.localTransferPicker.transferDoneN = 0
			m.localTransferPicker.transferFailedN = 0
		}
		return m, nil
	}
	if msg.Type == tea.KeyBackspace || msg.Type == tea.KeyDelete {
		if m.localTransferPicker.loading {
			return m, nil
		}
		m.localTransferPicker.loading = true
		m.localTransferPicker.loadingLabel = "Loading"
		m.localTransferPicker.loadingFrame = 0
		parent := filepath.Dir(m.localTransferPicker.path)
		return m, tea.Batch(pickerProgressTickCmd(), loadLocalTransferFilesCmd(parent))
	}
	if keyIsSpace(msg) {
		if m.localTransferPicker.loading || len(m.localTransferPicker.entries) == 0 {
			return m, nil
		}
		entry := m.localTransferPicker.entries[m.localTransferPicker.idx]
		if entry.IsDir {
			return m, nil
		}
		if m.localTransferPicker.selected[entry.Path] {
			delete(m.localTransferPicker.selected, entry.Path)
		} else {
			m.localTransferPicker.selected[entry.Path] = true
		}
		return m, nil
	}
	if keyIsUp(msg) {
		if m.localTransferPicker.idx > 0 {
			m.localTransferPicker.idx--
		}
		return m, nil
	}
	if keyIsDown(msg) {
		if m.localTransferPicker.idx < len(m.localTransferPicker.entries)-1 {
			m.localTransferPicker.idx++
		}
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		if m.localTransferPicker.loading || len(m.localTransferPicker.entries) == 0 {
			return m, nil
		}
		entry := m.localTransferPicker.entries[m.localTransferPicker.idx]
		if entry.IsDir {
			m.localTransferPicker.loading = true
			m.localTransferPicker.loadingLabel = "Loading"
			m.localTransferPicker.loadingFrame = 0
			return m, tea.Batch(pickerProgressTickCmd(), loadLocalTransferFilesCmd(entry.Path))
		}
		return m, nil
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && (msg.Runes[0] == 't' || msg.Runes[0] == 'T') {
		if m.localTransferPicker.loading || len(m.localTransferPicker.entries) == 0 {
			return m, nil
		}
		if m.Daemon == nil {
			return m, PrintToScrollback(m.renderError("No worker connection available."))
		}
		if len(m.localTransferPicker.selected) > 0 {
			localPaths := make([]string, 0, len(m.localTransferPicker.selected))
			for p := range m.localTransferPicker.selected {
				localPaths = append(localPaths, p)
			}
			m.localTransferPicker.transferMode = true
			m.localTransferPicker.transferDone = false
			m.localTransferPicker.transferTo = "worker working directory (.)"
			m.localTransferPicker.transferWant = len(localPaths)
			m.localTransferPicker.transferGot = nil
			m.localTransferPicker.transferErrs = nil
			m.localTransferPicker.transferBytes = 0
			m.localTransferPicker.transferElapsed = 0
			m.localTransferPicker.transferStarted = time.Now()
			m.localTransferPicker.transferCurrent = ""
			m.localTransferPicker.transferDoneN = 0
			m.localTransferPicker.transferFailedN = 0
			m.localTransferPicker.loading = true
			m.localTransferPicker.loadingLabel = "Transferring"
			m.localTransferPicker.loadingFrame = 0
			notice := FooterMeta.Render(fmt.Sprintf("Uploading %d local file(s) to remote host...", len(localPaths)))
			return m, tea.Batch(PrintToScrollback(notice), pickerProgressTickCmd(), uploadLocalFilesToRemoteCmd(m.Daemon, localPaths, "."))
		}
		entry := m.localTransferPicker.entries[m.localTransferPicker.idx]
		if entry.IsDir {
			return m, PrintToScrollback(FooterMeta.Render("Select one or more files with Space before pressing T."))
		}
		m.localTransferPicker.transferMode = true
		m.localTransferPicker.transferDone = false
		m.localTransferPicker.transferTo = "worker working directory (.)"
		m.localTransferPicker.transferWant = 1
		m.localTransferPicker.transferGot = nil
		m.localTransferPicker.transferErrs = nil
		m.localTransferPicker.transferBytes = 0
		m.localTransferPicker.transferElapsed = 0
		m.localTransferPicker.transferStarted = time.Now()
		m.localTransferPicker.transferCurrent = ""
		m.localTransferPicker.transferDoneN = 0
		m.localTransferPicker.transferFailedN = 0
		m.localTransferPicker.loading = true
		m.localTransferPicker.loadingLabel = "Transferring"
		m.localTransferPicker.loadingFrame = 0
		notice := FooterMeta.Render("Uploading 1 local file to remote host...")
		return m, tea.Batch(PrintToScrollback(notice), pickerProgressTickCmd(), uploadLocalFilesToRemoteCmd(m.Daemon, []string{entry.Path}, "."))
	}
	return m, nil
}
