package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Catppuccin icon mapping: known types and special file names map
// to their sheet, everything else falls back to the generic file.
func TestFileIconName(t *testing.T) {
	cases := map[string]string{
		"main.go":            "go.svg",
		"go.mod":             "go-mod.svg",
		"go.sum":             "go-mod.svg",
		"README.md":          "readme.svg",
		"docs/guide.md":      "markdown.svg",
		"data.json":          "json.svg",
		"icon.png":           "image.svg",
		"photo.jpeg":         "image.svg",
		"favicon.ico":        "favicon.svg",
		"vsgo.exe":           "exe.svg",
		"lib.dll":            "binary.svg",
		"archive.tar.gz":     "zip.svg",
		"index.html":         "html.svg",
		"style.css":          "css.svg",
		"app.js":             "javascript.svg",
		"comp.jsx":           "javascript-react.svg",
		"app.ts":             "typescript.svg",
		"comp.tsx":           "typescript-react.svg",
		"script.py":          "python.svg",
		"lib.rs":             "rust.svg",
		"Cargo.toml":         "cargo.svg",
		"Cargo.lock":         "cargo-lock.svg",
		"main.c":             "c.svg",
		"main.h":             "c-header.svg",
		"main.cpp":           "cpp.svg",
		"main.hpp":           "cpp-header.svg",
		"main.hxx":           "cpp-header.svg",
		"kernel.cu":          "cpp.svg",
		"kernel.cuh":         "cpp-header.svg",
		"KERNEL.CU":          "cpp.svg",
		"impl.tpp":           "cpp-header.svg",
		"impl.ipp":           "cpp-header.svg",
		"fast.inl":           "cpp-header.svg",
		"mod.ixx":            "cpp.svg",
		"stub.pyi":           "python.svg",
		"mod.mts":            "typescript.svg",
		"mod.cts":            "typescript.svg",
		"Program.cs":         "csharp.svg",
		"Main.java":          "java.svg",
		"run.sh":             "bash.svg",
		"setup.ps1":          "powershell.svg",
		"notes.txt":          "text.svg",
		"config.yaml":        "yaml.svg",
		"settings.toml":      "toml.svg",
		".gitignore":         "git.svg",
		".env.local":         "env.svg",
		"Dockerfile":         "docker.svg",
		"docker-compose.yml": "docker.svg",
		"Makefile":           "makefile.svg",
		"LICENSE":            "license.svg",
		"data.csv":           "csv.svg",
		"doc.pdf":            "pdf.svg",
		"mystery.xyz":        "_file.svg",
		"noext":              "_file.svg",
	}
	for name, want := range cases {
		if got := fileIconName(name); got != want {
			t.Errorf("fileIconName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Every embedded sheet must parse, in both flavours.
func TestCatppuccinIconsParse(t *testing.T) {
	loadCatppuccin()
	if len(catppuccinDark) == 0 || len(catppuccinLite) == 0 {
		t.Fatal("catppuccin flavour maps empty")
	}
	for name := range catppuccinDark {
		if catppuccinDark[name] == nil {
			t.Errorf("dark %s parsed to nil", name)
		}
		if catppuccinLite[name] == nil {
			t.Errorf("lite %s missing", name)
		}
	}
}

func TestFileIconsReactToThemeSwitch(t *testing.T) {
	loadCatppuccin()
	a := New()
	a.themeMode.Set("dark")
	var last *ui.SVG
	runs := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		a.viewCtx = c
		a.applyTheme(c)
		ui.Watch(func() string { return a.themeMode.Get() }, func(mode, prev string) {
			if mode != prev {
				a.applyTheme(c)
			}
		})
		ui.Image(func() ui.ImageSource {
			runs++
			last = a.catppuccinIcon("go.svg")
			return last
		})
	}, 400, 200)
	tt.Advance(50 * time.Millisecond)

	if last != catppuccinDark["go.svg"] {
		t.Fatalf("dark mode icon = %p, want dark %p", last, catppuccinDark["go.svg"])
	}
	before := runs

	a.themeMode.Set("light")
	tt.Advance(50 * time.Millisecond)
	if runs <= before {
		t.Fatalf("fileIcon binding did not re-run on theme switch (runs=%d)", runs)
	}
	if last != catppuccinLite["go.svg"] {
		t.Fatalf("light mode icon = %p, want light %p", last, catppuccinLite["go.svg"])
	}

	before = runs
	a.themeMode.Set("system")
	tt.Advance(50 * time.Millisecond)
	a.viewCtx.SetTheme(vscodeDarkTheme(0))
	tt.Advance(50 * time.Millisecond)
	if runs <= before {
		t.Fatalf("fileIcon binding did not re-run on system theme change (runs=%d)", runs)
	}
	if last != catppuccinDark["go.svg"] {
		t.Fatalf("system-dark icon = %p, want dark %p", last, catppuccinDark["go.svg"])
	}
}
