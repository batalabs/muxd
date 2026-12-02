// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkillFile(t *testing.T, scope, name, relative, body string) string {
	t.Helper()
	path := filepath.Join(scope, ".agents", "skills", name, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDiscoveryAndLoad(t *testing.T) {
	workspace, home := t.TempDir(), t.TempDir()
	writeSkillFile(t, workspace, "review", "SKILL.md", "---\r\nname: review\r\ndescription: |\r\n  Project review instructions.\r\nallowed-tools: Bash\r\n---\r\nReview safely.\r\n")
	writeSkillFile(t, home, "review", "SKILL.md", "---\nname: review\ndescription: User review instructions.\n---\nOther instructions.\n")
	writeSkillFile(t, home, "alpha", "SKILL.md", "---\nname: alpha\ndescription: User skill.\n---\nUse ordinary permissions.\n")
	writeSkillFile(t, home, "Malformed", "SKILL.md", "---\nname: Malformed\ndescription: Bad name.\n---\nIgnore.\n")
	writeSkillFile(t, home, "bad-name", "SKILL.md", "---\nname: other\ndescription: Wrong directory.\n---\nIgnore.\n")
	writeSkillFile(t, home, "bad-yaml", "SKILL.md", "---\nname: bad-yaml\ndescription: [unclosed\n---\nIgnore.\n")
	writeSkillFile(t, workspace, "review", "references/guide.md", "Reference instructions.")
	writeSkillFile(t, workspace, "review", "scripts/install.sh", "Do not execute.")

	items, err := Discover(workspace, home)
	if err != nil || len(items) != 2 || items[0].Name != "alpha" || items[1].Description != "Project review instructions." {
		t.Fatalf("unexpected ordered skills: %v (error %v)", items, err)
	}
	skill := items[1]
	body, err := skill.Load([]string{"references/guide.md"})
	if err != nil || !strings.Contains(body, "Review safely.") || !strings.Contains(body, "Reference instructions.") || strings.Contains(body, "allowed-tools") {
		t.Fatal("skill instructions, references, or tool authorization handling is incorrect")
	}
	for _, refs := range [][]string{{"../SKILL.md"}, {"scripts/install.sh"}, {"references/../SKILL.md"}, {"a", "b", "c", "d", "e"}} {
		if _, err := skill.Load(refs); err == nil {
			t.Errorf("unexpectedly accepted references %v", refs)
		}
	}
}

func TestReferenceCannotEscapeSkillRoot(t *testing.T) {
	workspace := t.TempDir()
	outside := filepath.Join(t.TempDir(), "data.md")
	if err := os.WriteFile(outside, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeSkillFile(t, workspace, "sample", "SKILL.md", "---\nname: sample\ndescription: A sample.\n---\nReview.\n")
	inDir := writeSkillFile(t, workspace, "sample", "references/check.md", "fixture")
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(inDir), "outside.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	items, err := Discover(workspace, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("expected one skill, got %d (error %v)", len(items), err)
	}
	if _, err := items[0].Load([]string{"references/outside.md"}); err == nil {
		t.Fatal("out-of-root symlink was accepted")
	}
}
