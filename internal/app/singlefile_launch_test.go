package app

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Single-file launch regressions (b72): path spellings, repeat
// delivery, and on-disk states around OpenFileOnlyLaunch that
// editor_only_test.go / launch_flags_test.go do not pin yet.

// normalizeLaunchFiles: clean + order-preserving dedup, relative and
// empty dropped. Slash/backslash spellings of one Windows path clean
// to the same key and dedup to one entry.
func TestNormalizeLaunchFilesPathForms(t *testing.T) {
	dir := t.TempDir()
	sep := string(filepath.Separator)
	a := filepath.Join(dir, "a.go")
	b := filepath.Join(dir, "b.go")
	uncleanA := dir + sep + "sub" + sep + ".." + sep + "." + sep + "a.go"
	space := filepath.Join(dir, "my dir", "my file.go")
	chinese := filepath.Join(dir, "目录", "文件.go")

	got := normalizeLaunchFiles([]string{"", "rel/a.go", "./a.go", "~/a.go", b, a, uncleanA, b, space, chinese, a})
	want := []string{b, a, space, chinese}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeLaunchFiles = %v, want %v (cleaned, deduped in order, relative dropped)", got, want)
	}
	if got := normalizeLaunchFiles(nil); len(got) != 0 {
		t.Fatalf("normalizeLaunchFiles(nil) = %v, want empty", got)
	}
	if runtime.GOOS == "windows" {
		slash := filepath.ToSlash(a)
		if slash == a {
			t.Fatalf("precondition: slash spelling %q equals backslash %q", slash, a)
		}
		if got := normalizeLaunchFiles([]string{a, slash}); len(got) != 1 || got[0] != a {
			t.Fatalf("normalizeLaunchFiles slash variants = %v, want [%s]", got, a)
		}
		upper := filepath.Join(dir, "A.GO")
		if got := normalizeLaunchFiles([]string{a, upper}); len(got) != 1 || got[0] != a {
			t.Fatalf("normalizeLaunchFiles case variants = %v, want [%s]", got, a)
		}
	}
}

// A repeat launch of the already-open file (exact or slash spelling)
// focuses the existing tab: same *Doc, still one doc/bundle.
func TestSingleFileLaunchRepeatFocusesExistingTab(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "note.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("note.txt")
	if !ok {
		t.Fatal("note.txt not opened on first launch")
	}
	bundles := len(a.bundles)

	a.OpenFileOnlyLaunch([]string{file}, false)
	tt.Advance(150 * time.Millisecond)
	if len(a.bufs.Docs()) != 1 || len(a.bundles) != bundles {
		t.Fatalf("repeat launch: docs=%d bundles=%d, want 1 doc / %d bundles", len(a.bufs.Docs()), len(a.bundles), bundles)
	}
	if d2, _ := a.bufs.Get("note.txt"); d2 != d {
		t.Fatal("repeat launch created a new doc, want same *Doc")
	}
	if a.activeRel.Peek() != "note.txt" {
		t.Fatalf("repeat launch activeRel = %q, want note.txt", a.activeRel.Peek())
	}

	if runtime.GOOS == "windows" {
		a.OpenFileOnlyLaunch([]string{filepath.ToSlash(file)}, false)
		tt.Advance(150 * time.Millisecond)
		if len(a.bufs.Docs()) != 1 {
			t.Fatalf("slash-variant launch docs = %d, want 1 (same file)", len(a.bufs.Docs()))
		}
		if d3, _ := a.bufs.Get("note.txt"); d3 != d {
			t.Fatal("slash-variant launch created a new doc, want same *Doc")
		}
	}
}

// A launch that spells an open Windows file in another case lands on
// that doc: the filesystem treats the two as one file.
func TestSingleFileLaunchCaseVariantReusesDoc(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("case-insensitive local paths are a Windows behavior")
	}
	tempSettingsFile(t)
	dir := t.TempDir()
	file := writeLaunchFile(t, dir, "note.txt")
	upper := filepath.Join(dir, "NOTE.TXT")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("note.txt")
	if !ok {
		t.Fatal("note.txt not opened on first launch")
	}

	a.OpenFileOnlyLaunch([]string{upper}, false)
	tt.Advance(150 * time.Millisecond)
	if n := len(a.bufs.Docs()); n != 1 {
		t.Fatalf("case-variant launch docs = %d, want 1 (one file, one tab)", n)
	}
	if d2, ok := a.bufs.Get("note.txt"); !ok || d2 != d {
		t.Fatal("case-variant launch created a new doc, want the open one")
	}
	if a.activeRel.Peek() != "note.txt" {
		t.Fatalf("case-variant launch activeRel = %q, want note.txt", a.activeRel.Peek())
	}
}

// Names with spaces and Chinese characters survive the whole
// editor-only launch path (root, relativize, tab).
func TestSingleFileLaunchSpacesAndChinese(t *testing.T) {
	tempSettingsFile(t)
	dir := filepath.Join(t.TempDir(), "my dir 目录")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := writeLaunchFile(t, dir, "中文 文件.txt")
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	tt.Advance(200 * time.Millisecond)
	if got := a.activeRel.Peek(); got != "中文 文件.txt" {
		t.Fatalf("activeRel = %q, want %q", got, "中文 文件.txt")
	}
	if _, ok := a.bufs.Get("中文 文件.txt"); !ok {
		t.Fatalf("spaced/chinese file not opened: %v", a.bufs.Docs())
	}
	if !tt.HasText("中文 文件.txt") {
		t.Fatalf("tab text missing spaced/chinese name: %q", tt.Texts())
	}
}

// File deleted between classify and open (the app seam receives the
// abs path anyway): no doc is opened and the failure surfaces as a
// visible error toast naming the file. (A path already missing at
// classify time lands in launchTarget.Ignored instead — covered in
// package main.)
func TestSingleFileLaunchDeletedFileShowsError(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone.txt")
	if err := os.WriteFile(gone, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1100, 750)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	a.OpenFileOnlyLaunch([]string{gone}, false)
	tt.Advance(250 * time.Millisecond)
	if a.bufs != nil && len(a.bufs.Docs()) != 0 {
		t.Fatalf("deleted file opened docs %v, want none", a.bufs.Docs())
	}
	if a.activeRel.Peek() != "" {
		t.Fatalf("deleted launch activeRel = %q, want empty (no placeholder tab)", a.activeRel.Peek())
	}
	found := false
	for _, m := range toasts {
		if strings.Contains(m, "gone.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no visible error for deleted file; toasts=%q", toasts)
	}
}

// A 0444 file opens editable in the editor, but saving is refused
// with a visible error and the bytes on disk stay untouched.
// Windows-only: POSIX saves go through rename, which a read-only
// target does not block.
func TestSingleFileLaunchReadonlyFileSaveRefused(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("read-only target only blocks the Windows save path")
	}
	tempSettingsFile(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "ro.txt")
	if err := os.WriteFile(file, []byte("orig\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(file, 0o644) })

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1100, 750)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt.Advance(200 * time.Millisecond)
	d, ok := a.bufs.Get("ro.txt")
	if !ok {
		t.Fatal("read-only file did not open")
	}
	if d.State != nil && d.State.ReadOnly {
		t.Fatal("project doc opened read-only in editor, want editable (save refuses instead)")
	}
	d.Buffer.Set("changed\n")
	if a.saveDoc(d) {
		t.Fatal("saveDoc(read-only file) = true, want refused")
	}
	tt.Advance(50 * time.Millisecond)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "orig\n" {
		t.Fatalf("read-only file on disk = %q, want unchanged %q", data, "orig\n")
	}
	if len(toasts) == 0 {
		t.Fatal("save refusal produced no visible error toast")
	}
}

// ~5 MiB of plain text (below the 16 MiB preview cap) opens as a
// normal editable doc and renders within a bounded Advance.
func TestSingleFileLaunchLargeFileOpens(t *testing.T) {
	tempSettingsFile(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "big.txt")
	content := strings.Repeat("launch line\n", 450_000) // ~5.4 MiB
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenFileOnlyLaunch([]string{file}, false)
	tt := ui.NewTester(a.View, 1100, 750)
	// Bounded stepping: editor mount/layout for a multi-MB doc may
	// need several frames; it must mount within the budget (editor
	// glyphs are canvas-drawn, so the mount seam is the editor
	// state, not a Text node).
	mounted := false
	for range 15 {
		tt.Advance(200 * time.Millisecond)
		if a.activeEditorState() != nil && tt.HasText("big.txt") {
			mounted = true
			break
		}
	}
	if !mounted {
		t.Fatalf("editor did not mount/render within budget: texts=%q", tt.Texts())
	}
	if got := a.activeRel.Peek(); got != "big.txt" {
		t.Fatalf("activeRel = %q, want big.txt", got)
	}
	d, ok := a.bufs.Get("big.txt")
	if !ok {
		t.Fatal("large file did not open")
	}
	if d.Truncated {
		t.Fatal("5 MiB file opened as truncated preview, want full editable doc")
	}
	if got := d.Buffer.String(); got != content {
		t.Fatalf("buffer len = %d, want full %d bytes", len(got), len(content))
	}
}
