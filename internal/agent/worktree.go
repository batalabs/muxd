package agent

import (
	"fmt"

	"github.com/batalabs/muxd/internal/checkpoint"
	"github.com/batalabs/muxd/internal/domain"
)

func (a *Service) recordWorktreeChange(root string, before checkpoint.Worktree, generated map[string]bool) {
	after, err := checkpoint.CaptureWorktree(root, &before, generated)
	if err != nil {
		a.errorf("agent: capture checkpoint: %v", err)
		return
	}
	if before.Tree == after.Tree {
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.session == nil {
		return
	}
	ref := fmt.Sprintf("refs/muxd/%s/%s", a.session.ID, domain.NewUUID())
	change, err := checkpoint.SaveChange(root, ref, before, after, a.checkpointNumber+1)
	if err != nil {
		a.errorf("agent: save checkpoint: %v", err)
		return
	}
	a.checkpointNumber++
	a.checkpoints = append(a.checkpoints, change)
	a.redoStack = nil
}

// RestoreWorktree applies an undo or redo in the daemon's repository.
func (a *Service) RestoreWorktree(redo bool) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.running {
		return 0, fmt.Errorf("wait for the current turn to finish")
	}
	if !a.gitAvailable || a.gitRepoRoot == "" {
		return 0, fmt.Errorf("the worker is outside a Git repository")
	}

	source, target := &a.checkpoints, &a.redoStack
	action := "undo"
	if redo {
		source, target = target, source
		action = "redo"
	}
	if len(*source) == 0 {
		return 0, fmt.Errorf("nothing to %s in this session", action)
	}
	last := len(*source) - 1
	change := (*source)[last]
	if err := change.Apply(a.gitRepoRoot, redo); err != nil {
		return 0, fmt.Errorf("cannot %s the checkpoint: %w", action, err)
	}
	*source = (*source)[:last]
	*target = append(*target, change)
	return change.TurnNumber, nil
}
