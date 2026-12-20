package lsp

import (
	"context"
	"errors"
	"os"
	"path"
	"sort"
	"time"

	"vsgo/internal/langid"
)

// Spec describes one language server. Servers for a language form a
// preference chain: first found on the hosting machine wins.
type Spec struct {
	Name        string
	Command     string
	Args        []string
	Extensions  map[string]string // ".go" -> languageID "go"
	RootMarkers []string          // files/dirs marking a project root, probed upward
	// InitOptions is sent as initializationOptions when set.
	InitOptions map[string]any
	// NeedsDataDir passes `-data <abs>/.vsgo/<name>-data` (created first).
	NeedsDataDir bool
}

var registry = []Spec{
	{
		Name:        "gopls",
		Command:     "gopls",
		Extensions:  map[string]string{".go": "go"},
		RootMarkers: []string{"go.mod", "go.work", ".git"},
	},
	{
		Name:        "ty",
		Command:     "ty",
		Args:        []string{"server"},
		Extensions:  map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", ".git"},
	},
	{
		Name:        "pyrefly",
		Command:     "pyrefly",
		Args:        []string{"lsp"},
		Extensions:  map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", ".git"},
	},
	{
		Name:        "pyright",
		Command:     "pyright-langserver",
		Args:        []string{"--stdio"},
		Extensions:  map[string]string{".py": "python", ".pyi": "python"},
		RootMarkers: []string{"pyproject.toml", "setup.py", ".git"},
	},
	{
		Name:    "vtsls",
		Command: "vtsls",
		Args:    []string{"--stdio"},
		Extensions: map[string]string{
			".ts": "typescript", ".tsx": "typescriptreact", ".mts": "typescript", ".cts": "typescript",
			".js": "javascript", ".jsx": "javascriptreact",
			".mjs": "javascript", ".cjs": "javascript",
		},
		RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
	},
	{
		Name:    "typescript-language-server",
		Command: "typescript-language-server",
		Args:    []string{"--stdio"},
		Extensions: map[string]string{
			".ts": "typescript", ".tsx": "typescriptreact", ".mts": "typescript", ".cts": "typescript",
			".js": "javascript", ".jsx": "javascriptreact",
			".mjs": "javascript", ".cjs": "javascript",
		},
		RootMarkers: []string{"tsconfig.json", "package.json", ".git"},
	},
	{
		Name:    "clangd",
		Command: "clangd",
		Extensions: map[string]string{
			".c": "c", ".h": "c",
			".cpp": "cpp", ".cc": "cpp", ".cxx": "cpp", ".c++": "cpp", ".ixx": "cpp",
			".hpp": "cpp", ".hh": "cpp", ".hxx": "cpp", ".h++": "cpp",
			".tpp": "cpp", ".ipp": "cpp", ".inl": "cpp", ".txx": "cpp",
			// .cu rides the cpp languageID (no "cuda" languageID exists).
			".cu": "cpp", ".cuh": "cpp",
		},
		// Omit CMakeLists.txt: subdirectory CMakeLists would trap clangd inside a subfolder.
		RootMarkers: []string{".clangd", "compile_commands.json", "build/compile_commands.json", ".git"},
	},
	// C#: Roslyn LSP preferred, csharp-ls fallback.
	{
		Name:        "roslyn-language-server",
		Command:     "roslyn-language-server",
		Args:        []string{"--stdio"},
		Extensions:  map[string]string{".cs": "csharp"},
		RootMarkers: []string{"global.json", ".git"},
		InitOptions: map[string]any{"autoLoadProjects": 500},
	},
	{
		Name:        "csharp-ls",
		Command:     "csharp-ls",
		Extensions:  map[string]string{".cs": "csharp"},
		RootMarkers: []string{"global.json", ".git"},
	},
	// Java: Eclipse JDT LS via a `jdtls` launcher on PATH (JDK 21+).
	{
		Name:         "jdtls",
		Command:      "jdtls",
		Extensions:   map[string]string{".java": "java"},
		RootMarkers:  []string{"pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", ".project", ".git"},
		NeedsDataDir: true,
	},
}

// SpecsForLanguage returns the preference chain for languageID (fastest first).
func SpecsForLanguage(languageID string) []Spec {
	var out []Spec
	for _, s := range registry {
		for _, id := range s.Extensions {
			if id == languageID {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

func SpecForLanguage(languageID string) (Spec, bool) {
	specs := SpecsForLanguage(languageID)
	if len(specs) == 0 {
		return Spec{}, false
	}
	return specs[0], true
}

// LanguageIDForPath maps a path to a languageID, or "" if unserved.
func LanguageIDForPath(relPath string) string {
	return langid.ForPath(relPath)
}

// LanguageInfo is one served languageID with its extensions.
type LanguageInfo struct {
	ID         string
	Extensions []string
}

// AllLanguages returns every served languageID, sorted.
func AllLanguages() []LanguageInfo {
	byID := map[string]map[string]bool{}
	for _, s := range registry {
		for ext, id := range s.Extensions {
			if byID[id] == nil {
				byID[id] = map[string]bool{}
			}
			byID[id][ext] = true
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]LanguageInfo, 0, len(ids))
	for _, id := range ids {
		exts := make([]string, 0, len(byID[id]))
		for ext := range byID[id] {
			exts = append(exts, ext)
		}
		sort.Strings(exts)
		out = append(out, LanguageInfo{ID: id, Extensions: exts})
	}
	return out
}

type cachedRootStat struct {
	exists bool
	at     time.Time
}

const rootStatTTL = 30 * time.Second

func (m *Manager) clearRootStatCache() {
	m.rootStatMu.Lock()
	m.rootStats = nil
	m.rootStatMu.Unlock()
}

func (m *Manager) rootMarkerExists(candidate string) bool {
	now := time.Now()
	m.rootStatMu.Lock()
	if ent, ok := m.rootStats[candidate]; ok && now.Sub(ent.at) < rootStatTTL {
		m.rootStatMu.Unlock()
		return ent.exists
	}
	m.rootStatMu.Unlock()
	ctx := m.lifeCtx
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := m.t.Stat(ctx, candidate)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	exists := err == nil
	m.rootStatMu.Lock()
	if m.rootStats == nil {
		m.rootStats = map[string]cachedRootStat{}
	}
	m.rootStats[candidate] = cachedRootStat{exists: exists, at: time.Now()}
	m.rootStatMu.Unlock()
	return exists
}

func (m *Manager) findRoot(spec Spec, docURI string) (rootRel, rootURI string) {
	rel, ok := m.t.URIToRel(docURI)
	if !ok {
		return ".", m.t.RelURI(".")
	}
	dir := path.Dir(rel)
	for {
		for _, marker := range spec.RootMarkers {
			candidate := marker
			if dir != "." {
				candidate = dir + "/" + marker
			}
			if m.rootMarkerExists(candidate) {
				return dir, m.t.RelURI(dir)
			}
		}
		if dir == "." || dir == "/" {
			break
		}
		dir = path.Dir(dir)
	}
	return ".", m.t.RelURI(".")
}
