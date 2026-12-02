// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package skills discovers and reads local Agent Skills.
package skills

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	MaxReferences = 4
	maxSkillBytes = 64 << 10
	maxRefBytes   = 16 << 10
	relativeRoot  = ".agents/skills"
)

var validName = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")

type Skill struct {
	Name        string
	Description string
	Directory   string
	scope       string
}

// Discover selects project skills first, then fills missing names from the user's skills.
func Discover(workspace, home string) ([]Skill, error) {
	selected := make(map[string]Skill)
	for _, scope := range []string{workspace, home} {
		if scope == "" {
			continue
		}
		root, err := openSkillsRoot(scope)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			root.Close()
			return nil, err
		}
		if len(entries) > 512 {
			root.Close()
			return nil, fmt.Errorf("too many entries in %s", root.Name())
		}
		for _, entry := range entries {
			dir := entry.Name()
			if !entry.IsDir() || len(dir) > 64 || !validName.MatchString(dir) {
				continue
			}
			if _, exists := selected[dir]; exists {
				continue
			}
			skillRoot, err := root.OpenRoot(dir)
			if err != nil {
				continue
			}
			content, err := readText(skillRoot, "SKILL.md", maxSkillBytes)
			skillRoot.Close()
			if err != nil {
				continue
			}
			description, _, err := parse(content, dir)
			if err == nil {
				selected[dir] = Skill{dir, description, filepath.Join(root.Name(), dir), scope}
			}
		}
		root.Close()
	}
	list := make([]Skill, 0, len(selected))
	for _, skill := range selected {
		list = append(list, skill)
	}
	slices.SortFunc(list, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// Load reads the selected skill and explicitly requested documentation.
func (skill Skill) Load(references []string) (string, error) {
	if len(references) > MaxReferences {
		return "", fmt.Errorf("at most %d skill references can be loaded", MaxReferences)
	}
	root, err := openSkillsRoot(skill.scope)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := root.OpenRoot(skill.Name)
	if err != nil {
		return "", err
	}
	defer dir.Close()

	content, err := readText(dir, "SKILL.md", maxSkillBytes)
	if err != nil {
		return "", err
	}
	_, body, err := parse(content, skill.Name)
	if err != nil {
		return "", err
	}

	var out strings.Builder
	out.WriteString(body)
	for _, reference := range references {
		clean := filepath.ToSlash(reference)
		ext := strings.ToLower(filepath.Ext(clean))
		if !fs.ValidPath(clean) || !strings.HasPrefix(clean, "references/") || (ext != ".md" && ext != ".txt") {
			return "", fmt.Errorf("reference %q must be a Markdown or text file under references/", reference)
		}
		text, err := readText(dir, filepath.FromSlash(clean), maxRefBytes)
		if err != nil {
			return "", fmt.Errorf("skill reference %q: %w", reference, err)
		}
		fmt.Fprintf(&out, "\n\nReference %s\n%s", clean, text)
	}
	return out.String(), nil
}

func openSkillsRoot(scope string) (*os.Root, error) {
	root, err := os.OpenRoot(scope)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.OpenRoot(filepath.FromSlash(relativeRoot))
}

func readText(root *os.Root, name string, limit int64) (string, error) {
	info, err := root.Stat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", fmt.Errorf("%s must be a regular text file of at most %d bytes", name, limit)
	}
	file, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) {
		return "", fmt.Errorf("%s exceeds the size limit or is not UTF-8 text", name)
	}
	text := string(data)
	if strings.ContainsFunc(text, func(r rune) bool {
		return (r < 32 && r != '\n' && r != '\r' && r != '\t') || (r >= 0x7f && r <= 0x9f)
	}) {
		return "", fmt.Errorf("%s contains terminal control characters", name)
	}
	return text, nil
}

func parse(content, directory string) (description, body string, err error) {
	content = strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n")
	front, ok := strings.CutPrefix(content, "---\n")
	if !ok {
		return "", "", errors.New("missing skill frontmatter")
	}
	metadata, body, ok := strings.Cut(front, "\n---\n")
	if !ok {
		return "", "", errors.New("unterminated skill frontmatter")
	}
	body = strings.TrimSpace(body)
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(metadata), &doc); err != nil {
		return "", "", err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", "", errors.New("skill frontmatter must be a mapping")
	}
	fields := doc.Content[0].Content
	values := make(map[string]string, 2)
	for i := 0; i < len(fields); i += 2 {
		key, value := fields[i].Value, fields[i+1]
		if key != "name" && key != "description" {
			continue
		}
		if _, duplicate := values[key]; duplicate || value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
			return "", "", fmt.Errorf("skill %s must be a single string", key)
		}
		values[key] = value.Value
	}
	description = strings.TrimSpace(values["description"])
	if values["name"] != directory || description == "" || utf8.RuneCountInString(description) > 1024 || body == "" {
		return "", "", errors.New("skill needs a matching name, description, and instruction body")
	}
	return description, body, nil
}
