package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

func TestHandleRemoteFilePickerKey_SpaceRuneTogglesSelection(t *testing.T) {
	t.Parallel()

	m := Model{
		remoteFilePicker: &RemoteFilePicker{
			active: true,
			entries: []daemon.RemoteFileEntry{
				{Name: "a.txt", Path: "/tmp/a.txt", IsDir: false},
			},
			selected: map[string]bool{},
		},
	}

	next, _ := m.handleRemoteFilePickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	got := next.(Model)
	if !got.remoteFilePicker.selected["/tmp/a.txt"] {
		t.Fatalf("expected remote file to be selected on space rune")
	}
}

func TestHandleRemoteFilePickerKey_TRuneTransfersSelection(t *testing.T) {
	t.Parallel()

	m := Model{
		Daemon: &daemon.DaemonClient{},
		remoteFilePicker: &RemoteFilePicker{
			active: true,
			entries: []daemon.RemoteFileEntry{
				{Name: "a.txt", Path: "/tmp/a.txt", IsDir: false},
			},
			selected: map[string]bool{"/tmp/a.txt": true},
		},
	}

	_, cmd := m.handleRemoteFilePickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if cmd == nil {
		t.Fatalf("expected transfer command for t key with selected file")
	}
}

func TestHandleRemoteFilePickerKey_CRuneClosesPicker(t *testing.T) {
	t.Parallel()

	m := Model{
		remoteFilePicker: &RemoteFilePicker{
			active:   true,
			selected: map[string]bool{},
		},
	}

	next, cmd := m.handleRemoteFilePickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	got := next.(Model)
	if got.remoteFilePicker != nil {
		t.Fatalf("expected remote file picker to be dismissed on c")
	}
	if cmd != nil {
		t.Fatalf("expected no command when closing picker")
	}
}

func TestHandleRemoteFilePickerKey_BRuneExitsTransferScreenWhenDone(t *testing.T) {
	t.Parallel()

	m := Model{
		remoteFilePicker: &RemoteFilePicker{
			active:       true,
			transferMode: true,
			transferDone: true,
		},
	}

	next, cmd := m.handleRemoteFilePickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	got := next.(Model)
	if !got.remoteFilePicker.active {
		t.Fatalf("expected picker to remain active on b")
	}
	if got.remoteFilePicker.transferMode {
		t.Fatalf("expected transfer screen to close on b")
	}
	if cmd != nil {
		t.Fatalf("expected no command when leaving transfer screen")
	}
}
