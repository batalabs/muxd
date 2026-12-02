// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

type RemoteFilePicker struct {
	active          bool
	path            string
	entries         []daemon.RemoteFileEntry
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
	selected        map[string]bool // full remote path -> selected for copy
	top             int             // scroll offset
}

type remoteFilesMsg struct {
	path    string
	entries []daemon.RemoteFileEntry
	err     error
}

type remoteFileCopiedMsg struct {
	localPaths []string
	errs       []string
	totalBytes int64
	elapsed    time.Duration
}

type remoteTransferProgressMsg struct {
	currentFile string
	done        int
	total       int
	failed      int
	totalBytes  int64
	elapsed     time.Duration
}

func NewRemoteFilePicker() *RemoteFilePicker {
	return &RemoteFilePicker{
		active:   true,
		path:     ".",
		selected: map[string]bool{},
	}
}

func (p *RemoteFilePicker) IsActive() bool { return p != nil && p.active }
func (p *RemoteFilePicker) Dismiss()       { p.active = false }

func (p *RemoteFilePicker) View(width, height int) string {
	if p.transferMode {
		return p.renderTransferView()
	}
	var b strings.Builder
	b.WriteString(FooterHead.Render("Remote Files (Worker)"))
	b.WriteString("\n")
	b.WriteString(FooterMeta.Render("  ↑↓ navigate  Space toggle  Enter open dir  T transfer/copy  Backspace parent  C/Esc close"))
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

func (p *RemoteFilePicker) renderTransferView() string {
	var b strings.Builder
	b.WriteString(FooterHead.Render("Remote -> Local Transfer"))
	b.WriteString("\n")
	if p.transferDone {
		b.WriteString("  " + TransferBadgeDoneStyle.Render("COMPLETE"))
	} else {
		b.WriteString("  " + TransferBadgeActiveStyle.Render("IN PROGRESS"))
	}
	b.WriteString("\n")
	if !p.transferDone {
		b.WriteString(TransferHintStyle.Render("  Copying files to your local machine. This screen stays visible until done."))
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
	b.WriteString(TransferSuccessStyle.Render(fmt.Sprintf("  Copied: %d file(s)", len(p.transferGot))))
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
		b.WriteString(TransferLabelStyle.Render("  Saved Paths"))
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

func loadRemoteFilesCmd(d *daemon.DaemonClient, path string) tea.Cmd {
	return func() tea.Msg {
		if d == nil {
			return remoteFilesMsg{err: fmt.Errorf("no worker connection")}
		}
		resp, err := d.ListRemoteFiles(path)
		if err != nil {
			return remoteFilesMsg{path: path, err: err}
		}
		return remoteFilesMsg{path: resp.Path, entries: resp.Entries}
	}
}

func copyRemoteFilesCmd(d *daemon.DaemonClient, remotePaths []string, localDir string) tea.Cmd {
	return func() tea.Msg {
		start := time.Now()
		var localPaths []string
		var errs []string
		var totalBytes int64
		for _, remotePath := range remotePaths {
			name, data, err := d.DownloadRemoteFile(remotePath)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", remotePath, err))
				if Prog != nil {
					Prog.Send(remoteTransferProgressMsg{
						currentFile: filepath.Base(remotePath),
						done:        len(localPaths) + len(errs),
						total:       len(remotePaths),
						failed:      len(errs),
						totalBytes:  totalBytes,
						elapsed:     time.Since(start),
					})
				}
				continue
			}
			dest := filepath.Join(localDir, name)
			base := name
			ext := filepath.Ext(name)
			stem := strings.TrimSuffix(base, ext)
			for i := 1; ; i++ {
				if _, err := os.Stat(dest); os.IsNotExist(err) {
					break
				}
				dest = filepath.Join(localDir, fmt.Sprintf("%s-%d%s", stem, i, ext))
			}
			if err := os.WriteFile(dest, data, 0o600); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", remotePath, err))
				if Prog != nil {
					Prog.Send(remoteTransferProgressMsg{
						currentFile: filepath.Base(remotePath),
						done:        len(localPaths) + len(errs),
						total:       len(remotePaths),
						failed:      len(errs),
						totalBytes:  totalBytes,
						elapsed:     time.Since(start),
					})
				}
				continue
			}
			localPaths = append(localPaths, dest)
			totalBytes += int64(len(data))
			if Prog != nil {
				Prog.Send(remoteTransferProgressMsg{
					currentFile: filepath.Base(remotePath),
					done:        len(localPaths) + len(errs),
					total:       len(remotePaths),
					failed:      len(errs),
					totalBytes:  totalBytes,
					elapsed:     time.Since(start),
				})
			}
		}
		return remoteFileCopiedMsg{
			localPaths: localPaths,
			errs:       errs,
			totalBytes: totalBytes,
			elapsed:    time.Since(start),
		}
	}
}

func (m Model) handleRemoteFilePickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && (msg.Runes[0] == 'c' || msg.Runes[0] == 'C') {
		m.remoteFilePicker.Dismiss()
		m.remoteFilePicker = nil
		return m, nil
	}
	if msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC {
		m.remoteFilePicker.Dismiss()
		m.remoteFilePicker = nil
		return m, nil
	}
	if m.remoteFilePicker.transferMode {
		if m.remoteFilePicker.transferDone && msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && (msg.Runes[0] == 'b' || msg.Runes[0] == 'B') {
			m.remoteFilePicker.transferMode = false
			m.remoteFilePicker.transferDone = false
			m.remoteFilePicker.transferTo = ""
			m.remoteFilePicker.transferWant = 0
			m.remoteFilePicker.transferGot = nil
			m.remoteFilePicker.transferErrs = nil
			m.remoteFilePicker.transferBytes = 0
			m.remoteFilePicker.transferElapsed = 0
			m.remoteFilePicker.transferStarted = time.Time{}
			m.remoteFilePicker.transferCurrent = ""
			m.remoteFilePicker.transferDoneN = 0
			m.remoteFilePicker.transferFailedN = 0
		}
		return m, nil
	}
	if msg.Type == tea.KeyBackspace || msg.Type == tea.KeyDelete {
		if m.remoteFilePicker.loading {
			return m, nil
		}
		m.remoteFilePicker.loading = true
		m.remoteFilePicker.loadingLabel = "Loading"
		m.remoteFilePicker.loadingFrame = 0
		parent := filepath.Dir(m.remoteFilePicker.path)
		return m, tea.Batch(pickerProgressTickCmd(), loadRemoteFilesCmd(m.Daemon, parent))
	}
	if keyIsSpace(msg) {
		if m.remoteFilePicker.loading || len(m.remoteFilePicker.entries) == 0 {
			return m, nil
		}
		entry := m.remoteFilePicker.entries[m.remoteFilePicker.idx]
		if entry.IsDir {
			return m, nil
		}
		if m.remoteFilePicker.selected[entry.Path] {
			delete(m.remoteFilePicker.selected, entry.Path)
		} else {
			m.remoteFilePicker.selected[entry.Path] = true
		}
		return m, nil
	}
	if keyIsUp(msg) {
		if m.remoteFilePicker.idx > 0 {
			m.remoteFilePicker.idx--
		}
		return m, nil
	}
	if keyIsDown(msg) {
		if m.remoteFilePicker.idx < len(m.remoteFilePicker.entries)-1 {
			m.remoteFilePicker.idx++
		}
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		if m.remoteFilePicker.loading || len(m.remoteFilePicker.entries) == 0 {
			return m, nil
		}
		entry := m.remoteFilePicker.entries[m.remoteFilePicker.idx]
		if entry.IsDir {
			m.remoteFilePicker.loading = true
			m.remoteFilePicker.loadingLabel = "Loading"
			m.remoteFilePicker.loadingFrame = 0
			return m, tea.Batch(pickerProgressTickCmd(), loadRemoteFilesCmd(m.Daemon, entry.Path))
		}
		return m, nil
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && (msg.Runes[0] == 't' || msg.Runes[0] == 'T') {
		if m.remoteFilePicker.loading || len(m.remoteFilePicker.entries) == 0 {
			return m, nil
		}
		if len(m.remoteFilePicker.selected) > 0 {
			var remotePaths []string
			for p := range m.remoteFilePicker.selected {
				remotePaths = append(remotePaths, p)
			}
			localDir, _ := os.Getwd()
			m.remoteFilePicker.transferMode = true
			m.remoteFilePicker.transferDone = false
			m.remoteFilePicker.transferTo = localDir
			m.remoteFilePicker.transferWant = len(remotePaths)
			m.remoteFilePicker.transferGot = nil
			m.remoteFilePicker.transferErrs = nil
			m.remoteFilePicker.transferBytes = 0
			m.remoteFilePicker.transferElapsed = 0
			m.remoteFilePicker.transferStarted = time.Now()
			m.remoteFilePicker.transferCurrent = ""
			m.remoteFilePicker.transferDoneN = 0
			m.remoteFilePicker.transferFailedN = 0
			m.remoteFilePicker.loading = true
			m.remoteFilePicker.loadingLabel = "Transferring"
			m.remoteFilePicker.loadingFrame = 0
			notice := FooterMeta.Render(fmt.Sprintf("Copying %d remote file(s)...", len(remotePaths)))
			return m, tea.Batch(PrintToScrollback(notice), pickerProgressTickCmd(), copyRemoteFilesCmd(m.Daemon, remotePaths, localDir))
		}
		entry := m.remoteFilePicker.entries[m.remoteFilePicker.idx]
		if entry.IsDir {
			return m, PrintToScrollback(FooterMeta.Render("Select one or more files with Space before pressing T."))
		}
		localDir, _ := os.Getwd()
		m.remoteFilePicker.transferMode = true
		m.remoteFilePicker.transferDone = false
		m.remoteFilePicker.transferTo = localDir
		m.remoteFilePicker.transferWant = 1
		m.remoteFilePicker.transferGot = nil
		m.remoteFilePicker.transferErrs = nil
		m.remoteFilePicker.transferBytes = 0
		m.remoteFilePicker.transferElapsed = 0
		m.remoteFilePicker.transferStarted = time.Now()
		m.remoteFilePicker.transferCurrent = ""
		m.remoteFilePicker.transferDoneN = 0
		m.remoteFilePicker.transferFailedN = 0
		m.remoteFilePicker.loading = true
		m.remoteFilePicker.loadingLabel = "Transferring"
		m.remoteFilePicker.loadingFrame = 0
		notice := FooterMeta.Render("Copying 1 remote file...")
		return m, tea.Batch(PrintToScrollback(notice), pickerProgressTickCmd(), copyRemoteFilesCmd(m.Daemon, []string{entry.Path}, localDir))
	}
	return m, nil
}
