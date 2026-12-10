package app

import (
	"embed"
	"path"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// File/folder type icons are the Catppuccin VS Code icon theme
// (MIT, see catppuccin/LICENSE), embedded for the mocha (dark) and
// latte (light) flavours and switched with the window theme. They
// render via ui.Image, which shows an SVG in its own colors —
// ui.Icon would tint every stroke to the text color and the set
// would come out monochrome (user-reported: "no color").

//go:embed catppuccin/mocha/*.svg catppuccin/latte/*.svg
var catppuccinFS embed.FS

var (
	catppuccinOnce sync.Once
	catppuccinDark map[string]*ui.SVG
	catppuccinLite map[string]*ui.SVG
)

func loadCatppuccin() {
	catppuccinOnce.Do(func() {
		load := func(dir string) map[string]*ui.SVG {
			entries, err := catppuccinFS.ReadDir(dir)
			if err != nil {
				panic(err)
			}
			out := map[string]*ui.SVG{}
			for _, e := range entries {
				data, err := catppuccinFS.ReadFile(dir + "/" + e.Name())
				if err != nil {
					panic(err)
				}
				out[e.Name()] = ui.MustParseSVG(data)
			}
			return out
		}
		catppuccinDark = load("catppuccin/mocha")
		catppuccinLite = load("catppuccin/latte")
	})
}

// catppuccinIcon resolves an icon file name (e.g. "go.svg") in the
// flavour matching the current theme, falling back to the generic
// file sheet. Call from a binding so theme flips re-pick it.
func (a *App) catppuccinIcon(name string) *ui.SVG {
	loadCatppuccin()
	set := catppuccinLite
	if a.effectiveDark() {
		set = catppuccinDark
	}
	if svg, ok := set[name]; ok {
		return svg
	}
	return set["_file.svg"]
}

// fileIconName maps a file name to its Catppuccin icon file.
func fileIconName(name string) string {
	base := path.Base(name)
	lower := strings.ToLower(base)
	switch {
	case lower == "go.mod" || lower == "go.sum":
		return "go-mod.svg"
	case lower == "cargo.toml":
		return "cargo.svg"
	case lower == "cargo.lock":
		return "cargo-lock.svg"
	case strings.HasPrefix(lower, "readme"):
		return "readme.svg"
	case strings.HasPrefix(lower, "license") || strings.HasPrefix(lower, "licence"):
		return "license.svg"
	case lower == "makefile":
		return "makefile.svg"
	case strings.HasPrefix(lower, "dockerfile") || strings.HasPrefix(lower, "docker-compose"):
		return "docker.svg"
	case lower == ".gitignore":
		return "git.svg"
	case strings.HasPrefix(lower, ".env"):
		return "env.svg"
	case strings.HasSuffix(lower, ".lock"):
		return "lock.svg"
	case lower == "favicon.ico":
		return "favicon.svg"
	}
	switch strings.ToLower(path.Ext(base)) {
	case ".go":
		return "go.svg"
	case ".md", ".markdown", ".mdx":
		return "markdown.svg"
	case ".json":
		return "json.svg"
	case ".toml":
		return "toml.svg"
	case ".yaml", ".yml":
		return "yaml.svg"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".ico":
		return "image.svg"
	case ".pdf":
		return "pdf.svg"
	case ".txt":
		return "text.svg"
	case ".log":
		return "log.svg"
	case ".csv":
		return "csv.svg"
	case ".ts", ".mts", ".cts":
		return "typescript.svg"
	case ".tsx":
		return "typescript-react.svg"
	case ".js", ".mjs", ".cjs":
		return "javascript.svg"
	case ".jsx":
		return "javascript-react.svg"
	case ".py", ".pyw", ".pyi":
		return "python.svg"
	case ".rs":
		return "rust.svg"
	case ".html", ".htm":
		return "html.svg"
	case ".css", ".scss", ".sass", ".less":
		return "css.svg"
	case ".vue":
		return "vue.svg"
	case ".c":
		return "c.svg"
	case ".h":
		return "c-header.svg"
	case ".cpp", ".cc", ".cxx", ".cu":
		return "cpp.svg"
	case ".hpp", ".hh", ".hxx", ".cuh":
		return "cpp-header.svg"
	case ".cs":
		return "csharp.svg"
	case ".java":
		return "java.svg"
	case ".sh", ".bash", ".zsh":
		return "bash.svg"
	case ".ps1":
		return "powershell.svg"
	case ".bat", ".cmd":
		return "batch.svg"
	case ".exe":
		return "exe.svg"
	case ".dll", ".so", ".dylib", ".bin", ".o", ".a":
		return "binary.svg"
	case ".zip", ".tar", ".gz", ".tgz", ".xz", ".7z", ".rar":
		return "zip.svg"
	case ".db", ".sqlite", ".sqlite3", ".sql":
		return "database.svg"
	case ".mp3", ".wav", ".flac", ".ogg":
		return "audio.svg"
	case ".mp4", ".mkv", ".mov", ".webm", ".avi":
		return "video.svg"
	case ".ttf", ".otf", ".woff", ".woff2":
		return "font.svg"
	}
	return "_file.svg"
}

// fileIcon renders a file's Catppuccin type icon at 16px, in the
// set's own colors (ui.Image, not the monochrome-tinting ui.Icon).
func (a *App) fileIcon(name string) {
	icon := fileIconName(name)
	ui.Image(func() ui.ImageSource { return a.catppuccinIcon(icon) }).
		Style(s.Width(16), s.Height(16))
}

// folderIcon renders the folder sheet for rel, open when expanded.
func (a *App) folderIcon(rel string) {
	ui.Image(func() ui.ImageSource {
		name := "_folder.svg"
		if a.treeOpen.Has(rel) {
			name = "_folder_open.svg"
		}
		return a.catppuccinIcon(name)
	}).Style(s.Width(16), s.Height(16))
}
