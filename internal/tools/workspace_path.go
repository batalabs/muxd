// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrOutsideRoot reports a path that resolves outside the folder it is confined to.
var ErrOutsideRoot = errors.New("path is outside the allowed folder")

// maxLinkHops bounds symlink chains so a link loop cannot recurse forever.
const maxLinkHops = 40

// ResolveWithin resolves p against root and returns its absolute path with
// every symlink evaluated, including a dangling final link and links in
// parents that do not exist yet. It returns ErrOutsideRoot when the resolved
// path is not root or beneath it, so writing to the result cannot follow a
// link out of root. A relative p is taken from root; an empty p means root.
func ResolveWithin(root, p string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolving root %q: %w", root, err)
	}
	rootReal, err := resolveLinks(rootAbs, 0)
	if err != nil {
		return "", fmt.Errorf("resolving root %q: %w", root, err)
	}
	target := p
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootAbs, target)
	}
	real, err := resolveLinks(filepath.Clean(target), 0)
	if err != nil {
		return "", fmt.Errorf("resolving %q: %w", p, err)
	}
	if !pathWithin(rootReal, real) {
		return "", fmt.Errorf("%q: %w", p, ErrOutsideRoot)
	}
	return real, nil
}

// resolveLinks evaluates symlinks in the deepest existing part of path and
// appends the rest. Unlike filepath.EvalSymlinks it also follows a link whose
// target does not exist, since creating a file through it writes the target.
func resolveLinks(path string, hops int) (string, error) {
	if hops > maxLinkHops {
		return "", fmt.Errorf("too many symlinks at %q", path)
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		dest, err := os.Readlink(path)
		if err != nil {
			return "", fmt.Errorf("reading symlink %q: %w", path, err)
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(path), dest)
		}
		return resolveLinks(filepath.Clean(dest), hops+1)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	resolvedParent, err := resolveLinks(parent, hops)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(path)), nil
}
