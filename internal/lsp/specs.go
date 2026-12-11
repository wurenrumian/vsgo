package lsp

import (
	"path"
	"sort"
	"strings"
)

// Spec describes one language server: how to start it and which files it
// serves. The registry is intentionally data, so adding a server is a
// table entry, not new code.
//
// Selection follows the VS Code model: one fast, dedicated server per
// language, running on the machine that hosts the files. Where several
// servers serve a language they form a preference chain — the first one
// found on the hosting machine wins (probed in order at start time).
type Spec struct {
	Name        string
	Command     string
	Args        []string
	Extensions  map[string]string // ".go" -> languageID "go"
	RootMarkers []string          // files/dirs marking a project root, probed upward
	// InitOptions, when set, is sent as the initialize request's
	// initializationOptions.
	InitOptions map[string]any
	// NeedsDataDir asks the launcher to pass `-data <abs>/.vsgo/<name>-data`
	// (created on the hosting machine first). jdtls requires its own
	// workspace storage directory distinct from the project.
	NeedsDataDir bool
}

var registry = []Spec{
	{
		Name:        "gopls",
		Command:     "gopls",
		Extensions:  map[string]string{".go": "go"},
		RootMarkers: []string{"go.mod", "go.work", ".git"},
	},
	// Python, fastest first: ty (Astral, Rust) and pyrefly (Meta, Rust)
	// lap pyright (Node) by roughly an order of magnitude in LSP latency
	// benchmarks; pyright remains the most mature fallback.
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
			".cpp": "cpp", ".cc": "cpp", ".cxx": "cpp", ".hpp": "cpp", ".hh": "cpp", ".hxx": "cpp",
			// CUDA sources: clangd compiles .cu as CUDA/C++; no server
			// (or VS Code language) recognises a "cuda" languageID, so
			// they ride the cpp ID like .cpp files (T-0051).
			".cu": "cpp", ".cuh": "cpp",
		},
		RootMarkers: []string{"compile_commands.json", "CMakeLists.txt", ".git"},
	},
	// C#: Microsoft's official Roslyn LSP (dotnet tool
	// roslyn-language-server, needs a .NET runtime on the host), with
	// automatic solution loading. csharp-ls is the community fallback;
	// OmniSharp is legacy and intentionally not offered.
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
	// Java: Eclipse JDT LS (the server behind VS Code's Java extension).
	// Assumes a `jdtls` launcher on PATH (SDKMAN/Homebrew/pacman style);
	// it also needs JDK 21+ to run and imports Maven/Gradle projects.
	{
		Name:         "jdtls",
		Command:      "jdtls",
		Extensions:   map[string]string{".java": "java"},
		RootMarkers:  []string{"pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", ".project", ".git"},
		NeedsDataDir: true,
	},
}

// SpecsForLanguage returns the preference chain of specs serving a
// languageID (fastest first), possibly empty.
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

// SpecForLanguage returns the first-choice spec serving a languageID.
func SpecForLanguage(languageID string) (Spec, bool) {
	specs := SpecsForLanguage(languageID)
	if len(specs) == 0 {
		return Spec{}, false
	}
	return specs[0], true
}

// LanguageIDForPath maps a file path to an LSP languageID via the
// registry, or "" when no server serves it.
func LanguageIDForPath(relPath string) string {
	ext := strings.ToLower(path.Ext(relPath))
	for _, s := range registry {
		if id, ok := s.Extensions[ext]; ok {
			return id
		}
	}
	return ""
}

// LanguageInfo is one languageID the registry can serve, with the
// extensions that map to it (picker surfaces, T-0037 余项).
type LanguageInfo struct {
	ID         string
	Extensions []string
}

// AllLanguages returns every languageID served by the registry,
// sorted by ID, extensions sorted within each ID.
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
			if _, err := m.t.Stat(candidate); err == nil {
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
