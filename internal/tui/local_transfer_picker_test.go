package tui

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

func TestHandleLocalTransferPickerKey_SpaceTogglesFileSelection(t *testing.T) {
	t.Parallel()

	m := Model{
		localTransferPicker: &LocalTransferPicker{
			active:   true,
			entries:  []localTransferEntry{{Name: "a.txt", Path: "/tmp/a.txt", IsDir: false}},
			selected: map[string]bool{},
		},
	}

	next, _ := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	got := next.(Model)
	if !got.localTransferPicker.selected["/tmp/a.txt"] {
		t.Fatalf("expected file to be selected after first space")
	}

	next, _ = got.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	got = next.(Model)
	if got.localTransferPicker.selected["/tmp/a.txt"] {
		t.Fatalf("expected file to be unselected after second space")
	}
}

func TestHandleLocalTransferPickerKey_SpaceRuneTogglesFileSelection(t *testing.T) {
	t.Parallel()

	m := Model{
		localTransferPicker: &LocalTransferPicker{
			active:   true,
			entries:  []localTransferEntry{{Name: "a.txt", Path: "/tmp/a.txt", IsDir: false}},
			selected: map[string]bool{},
		},
	}

	next, _ := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	got := next.(Model)
	if !got.localTransferPicker.selected["/tmp/a.txt"] {
		t.Fatalf("expected file to be selected on space rune")
	}
}

func TestHandleLocalTransferPickerKey_SpaceIgnoresDirectories(t *testing.T) {
	t.Parallel()

	m := Model{
		localTransferPicker: &LocalTransferPicker{
			active:   true,
			entries:  []localTransferEntry{{Name: "dir", Path: "/tmp/dir", IsDir: true}},
			selected: map[string]bool{},
		},
	}

	next, _ := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	got := next.(Model)
	if len(got.localTransferPicker.selected) != 0 {
		t.Fatalf("expected directory not to be selectable")
	}
}

func TestHandleLocalTransferPickerKey_EnterOpensDirectory(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	subdir := filepath.Join(root, "sub")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}

	m := Model{
		Daemon: &daemon.DaemonClient{},
		localTransferPicker: &LocalTransferPicker{
			active: true,
			entries: []localTransferEntry{
				{Name: "sub", Path: subdir, IsDir: true},
			},
			selected: map[string]bool{},
		},
	}

	next, cmd := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	got := next.(Model)
	if !got.localTransferPicker.loading {
		t.Fatalf("expected picker to enter loading state before directory load")
	}
	if cmd == nil {
		t.Fatalf("expected command to load selected directory")
	}

	msg := cmd()
	var (
		filesMsg localTransferFilesMsg
		ok       bool
	)
	switch v := msg.(type) {
	case localTransferFilesMsg:
		filesMsg = v
		ok = true
	case tea.BatchMsg:
		for _, nested := range v {
			if nested == nil {
				continue
			}
			if m, isFiles := nested().(localTransferFilesMsg); isFiles {
				filesMsg = m
				ok = true
				break
			}
		}
	}
	if !ok {
		t.Fatalf("expected command to include localTransferFilesMsg, got %T", msg)
	}
	if filesMsg.err != nil {
		t.Fatalf("unexpected load error: %v", filesMsg.err)
	}
	if filesMsg.path != subdir {
		t.Fatalf("expected loaded path %q, got %q", subdir, filesMsg.path)
	}
}

func TestHandleLocalTransferPickerKey_TRuneTransfersSelection(t *testing.T) {
	t.Parallel()

	m := Model{
		Daemon: &daemon.DaemonClient{},
		localTransferPicker: &LocalTransferPicker{
			active: true,
			entries: []localTransferEntry{
				{Name: "a.txt", Path: "/tmp/a.txt", IsDir: false},
			},
			selected: map[string]bool{"/tmp/a.txt": true},
		},
	}

	_, cmd := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if cmd == nil {
		t.Fatalf("expected transfer command for t key with selected file")
	}
}

func TestHandleLocalTransferPickerKey_CRuneClosesPicker(t *testing.T) {
	t.Parallel()

	m := Model{
		localTransferPicker: &LocalTransferPicker{
			active:   true,
			selected: map[string]bool{},
		},
	}

	next, cmd := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	got := next.(Model)
	if got.localTransferPicker != nil {
		t.Fatalf("expected local transfer picker to be dismissed on c")
	}
	if cmd != nil {
		t.Fatalf("expected no command when closing picker")
	}
}

func TestHandleLocalTransferPickerKey_BRuneExitsTransferScreenWhenDone(t *testing.T) {
	t.Parallel()

	m := Model{
		localTransferPicker: &LocalTransferPicker{
			active:       true,
			transferMode: true,
			transferDone: true,
		},
	}

	next, cmd := m.handleLocalTransferPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	got := next.(Model)
	if !got.localTransferPicker.active {
		t.Fatalf("expected picker to remain active on b")
	}
	if got.localTransferPicker.transferMode {
		t.Fatalf("expected transfer screen to close on b")
	}
	if cmd != nil {
		t.Fatalf("expected no command when leaving transfer screen")
	}
}
