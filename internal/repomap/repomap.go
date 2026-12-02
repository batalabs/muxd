package repomap

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// SymbolKind represents the type of a code symbol.
type SymbolKind string

const (
	SymbolFunction  SymbolKind = "function"
	SymbolMethod    SymbolKind = "method"
	SymbolStruct    SymbolKind = "struct"
	SymbolInterface SymbolKind = "interface"
	SymbolClass     SymbolKind = "class"
	SymbolConst     SymbolKind = "const"
	SymbolVar       SymbolKind = "var"
	SymbolType      SymbolKind = "type"
)

// Symbol represents a single code symbol.
type Symbol struct {
	Name      string
	Kind      SymbolKind
	Signature string // e.g., "func Login(email, password string) (*User, error)"
	Line      int    // line number where defined
	Receiver  string // for methods, the receiver type
	Exported  bool   // whether symbol is exported/public
}

// FileSymbols contains all symbols for a single file.
type FileSymbols struct {
	Path    string
	Symbols []Symbol
}

// Config controls repo map behavior.
type Config struct {
	MaxFiles      int      // max files to include (default: 500)
	MaxTokens     int      // target token count (default: 2000)
	IncludeHidden bool     // include dotfiles (default: false)
	Extensions    []string // file extensions to parse (default: common languages)
}

// RepoMap is a cached map of the entire codebase.
type RepoMap struct {
	mu        sync.RWMutex
	rootDir   string
	files     map[string]*FileSymbols // path -> symbols
	formatted string                  // cached formatted output
	config    Config
}

// New creates a new RepoMap for the given directory.
func New(rootDir string, config Config) *RepoMap {
	if config.MaxFiles == 0 {
		config.MaxFiles = 500
	}
	if config.MaxTokens == 0 {
		config.MaxTokens = 2000
	}
	if len(config.Extensions) == 0 {
		config.Extensions = []string{".go", ".py", ".js", ".ts", ".tsx", ".java", ".rs", ".rb"}
	}
	return &RepoMap{
		rootDir: rootDir,
		files:   make(map[string]*FileSymbols),
		config:  config,
	}
}

// Build scans the codebase and builds the symbol map.
func (r *RepoMap) Build() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	newFiles := make(map[string]*FileSymbols)
	fileCount := 0

	err := filepath.WalkDir(r.rootDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip errors
		}
		if fileCount >= r.config.MaxFiles {
			return filepath.SkipAll
		}

		// Skip hidden directories and common exclusions
		if d.IsDir() {
			name := d.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "dist" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}

		// Check extension
		ext := filepath.Ext(path)
		if !r.hasExtension(ext) {
			return nil
		}

		// Extract symbols
		symbols, err := r.extractSymbols(path)
		if err != nil {
			return nil // skip files we can't parse
		}

		// Only include files with symbols
		if len(symbols) > 0 {
			newFiles[path] = &FileSymbols{
				Path:    path,
				Symbols: symbols,
			}
		}
		fileCount++
		return nil
	})

	if err != nil {
		return err
	}

	r.files = newFiles
	r.formatted = r.format()
	return nil
}

// Format returns the repo map as a formatted string for the LLM.
func (r *RepoMap) Format() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.formatted
}

// format builds the string representation.
func (r *RepoMap) format() string {
	var b strings.Builder

	// Group by directory
	dirs := make(map[string][]*FileSymbols)
	for _, f := range r.files {
		relPath, err := filepath.Rel(r.rootDir, f.Path)
		if err != nil {
			continue
		}
		dir := filepath.Dir(relPath)
		dirs[dir] = append(dirs[dir], f)
	}

	// Sort directories
	sortedDirs := make([]string, 0, len(dirs))
	for dir := range dirs {
		sortedDirs = append(sortedDirs, dir)
	}
	sort.Strings(sortedDirs)

	// Output each directory
	for _, dir := range sortedDirs {
		if dir == "." {
			b.WriteString("./\n")
		} else {
			b.WriteString(dir + "/\n")
		}

		files := dirs[dir]
		sort.Slice(files, func(i, j int) bool {
			return filepath.Base(files[i].Path) < filepath.Base(files[j].Path)
		})

		for fileIdx, f := range files {
			relFile, _ := filepath.Rel(r.rootDir, f.Path)
			filePrefix := "├── "
			if fileIdx == len(files)-1 {
				filePrefix = "└── "
			}
			b.WriteString(filePrefix + filepath.Base(relFile) + "\n")

			for i, sym := range f.Symbols {
				var symPrefix string
				if fileIdx == len(files)-1 {
					if i == len(f.Symbols)-1 {
						symPrefix = "    └── "
					} else {
						symPrefix = "    ├── "
					}
				} else {
					if i == len(f.Symbols)-1 {
						symPrefix = "│   └── "
					} else {
						symPrefix = "│   ├── "
					}
				}
				b.WriteString(symPrefix + sym.Signature + "\n")
			}
		}
		b.WriteString("\n")
	}

	out := b.String()

	// Enforce MaxTokens by truncating at the nearest newline.
	// Approximation: 4 characters ≈ 1 token.
	maxChars := r.config.MaxTokens * 4
	if maxChars > 0 && len(out) > maxChars {
		// Truncate at last newline within the limit.
		cut := strings.LastIndexByte(out[:maxChars], '\n')
		if cut < 0 {
			cut = maxChars
		}
		out = out[:cut] + "\n... (truncated)\n"
	}

	return out
}

// HasContent returns true if the repo map has any content.
func (r *RepoMap) HasContent() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.files) > 0
}

func (r *RepoMap) hasExtension(ext string) bool {
	for _, e := range r.config.Extensions {
		if e == ext {
			return true
		}
	}
	return false
}
