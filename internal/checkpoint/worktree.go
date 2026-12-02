package checkpoint

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/batalabs/muxd/internal/permissions"
)

// Worktree is the snapshot of tracked and previously generated files, with
// untracked names used to distinguish newly generated files from user files.
type Worktree struct {
	Tree      string
	head      string
	untracked map[string]bool
	created   []string
}

// CaptureWorktree builds a Git tree using a temporary index. The final capture
// also includes new files eligible for checkpointing.
func CaptureWorktree(root string, before *Worktree, generated map[string]bool) (Worktree, error) {
	var snapshot Worktree
	head, err := worktreeHead(root)
	if err != nil {
		return snapshot, err
	}
	snapshot.head = head
	indexTree, err := worktreeGit(root, "", nil, "write-tree")
	if err != nil {
		return snapshot, err
	}
	names, err := worktreeGit(root, "", nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return snapshot, err
	}
	index, err := os.CreateTemp("", "muxd-checkpoint-index-*")
	if err != nil {
		return snapshot, err
	}
	indexPath := index.Name()
	defer os.Remove(indexPath)
	if err := index.Close(); err != nil {
		return snapshot, err
	}
	if err := os.Remove(indexPath); err != nil {
		return snapshot, err
	}
	if _, err := worktreeGit(root, indexPath, nil, "read-tree", strings.TrimSpace(string(indexTree))); err != nil {
		return snapshot, err
	}
	if _, err := worktreeGit(root, indexPath, nil, "add", "--update", "--", "."); err != nil {
		return snapshot, err
	}

	snapshot.untracked = make(map[string]bool)
	var added bytes.Buffer
	for _, name := range strings.Split(string(names), "\x00") {
		if name == "" {
			continue
		}
		snapshot.untracked[name] = true
		created := before != nil && !before.untracked[name] && !generated[name]
		if (generated[name] || created) && !permissions.IsDeniedPath(name, root) && !strings.EqualFold(filepath.Base(name), "config.json") {
			added.WriteString(name)
			added.WriteByte(0)
			if created {
				snapshot.created = append(snapshot.created, name)
			}
		}
	}
	if added.Len() > 0 {
		if _, err := worktreeGit(root, indexPath, &added, "--literal-pathspecs", "add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return snapshot, err
		}
	}
	tree, err := worktreeGit(root, indexPath, nil, "write-tree")
	snapshot.Tree = strings.TrimSpace(string(tree))
	return snapshot, err
}

// Change applies a turn's Git delta without resetting the worktree or
// changing the real index.
type Change struct {
	Before, After string
	TurnNumber    int
	Created       []string
	head          string
}

// SaveChange anchors the two trees so Git maintenance cannot prune them.
func SaveChange(root, ref string, before, after Worktree, number int) (Change, error) {
	if before.head != after.head {
		return Change{}, fmt.Errorf("the Git HEAD changed during the turn")
	}
	change := Change{Before: ref + "/before", After: ref + "/after", TurnNumber: number, Created: after.created, head: before.head}
	updates := fmt.Sprintf("create %s %s\ncreate %s %s\n", change.Before, before.Tree, change.After, after.Tree)
	_, err := worktreeGit(root, "", strings.NewReader(updates), "update-ref", "--stdin")
	return change, err
}

// Apply restores the selected direction. git apply rejects a conflicting
// patch as a whole and operates on working files without staging changes.
func (c Change) Apply(root string, redo bool) error {
	head, err := worktreeHead(root)
	if err != nil {
		return err
	}
	if head != c.head {
		return fmt.Errorf("the Git HEAD changed since this checkpoint")
	}
	from, to := c.After, c.Before
	if redo {
		from, to = to, from
	}
	patch, err := worktreeGit(root, "", nil, "diff", "--no-ext-diff", "--no-textconv",
		"--no-renames", "--no-color", "--binary", "--full-index", "--ignore-submodules=all", "--src-prefix=a/", "--dst-prefix=b/", from, to, "--")
	if err != nil {
		return err
	}
	if len(patch) == 0 {
		return fmt.Errorf("this checkpoint has no applicable worktree changes")
	}
	_, err = worktreeGit(root, "", bytes.NewReader(patch), "-c", "apply.ignoreWhitespace=no", "apply", "--whitespace=nowarn", "-")
	return err
}

func worktreeHead(root string) (string, error) {
	out, err := worktreeGit(root, "", nil, "rev-parse", "--verify", "--quiet", "HEAD")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil // Unborn branch.
	}
	return strings.TrimSpace(string(out)), err
}

func worktreeGit(root, index string, input io.Reader, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Stdin = input
	if index != "" {
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+index)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %s: %w", args[0], strings.TrimSpace(stderr.String()), err)
	}
	return out, nil
}
