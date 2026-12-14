package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/transport"
)

// writeViewsFixture builds a project with a PNG, an SVG, a Markdown
// file and a deep Go file for the T-0022 view tests.
func writeViewsFixture(t *testing.T) string {
	t.Helper()
	dir := tempDirRetry(t)
	// 1x1 PNG via the stdlib encoder (deterministic bytes for the test).
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 0xff, A: 0xff})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"pic.png":         pngBuf.Bytes(),
		"img.svg":         []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10" fill="#3366cc"/></svg>`),
		"note.md":         []byte("# HelloTitle\n\n- itemone\n"),
		"main.go":         []byte("package main\n\nfunc main() {}\n"),
		"src/sub/deep.go": []byte("package sub\n\nfunc Deep() {}\n"),
	}
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func openViewsApp(t *testing.T, dir string) (*App, *ui.Tester) {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	return a, tt
}

// countingTransport records Read calls: proof the picture bytes came
// through the project Transport (the remote-consistency path), not a
// local file read.
type countingTransport struct {
	transport.Transport
	reads []string
}

func (c *countingTransport) Read(ctx context.Context, rel string) ([]byte, error) {
	c.reads = append(c.reads, rel)
	return c.Transport.Read(ctx, rel)
}

func TestImageDocReadsBytesThroughTransport(t *testing.T) {
	dir := writeViewsFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ct := &countingTransport{Transport: lt}
	m := buffers.NewManager(ct)
	d, err := m.Open("pic.png")
	if err != nil {
		t.Fatal(err)
	}
	if !d.IsImage {
		t.Fatal("pic.png doc is not marked IsImage")
	}
	found := false
	for _, r := range ct.reads {
		if r == "pic.png" {
			found = true
		}
	}
	if !found {
		t.Fatalf("transport Reads = %v, want pic.png read through Transport", ct.reads)
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, "pic.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(d.ImageData, onDisk) {
		t.Fatal("ImageData does not match the transport bytes")
	}
	if d.Buffer.String() != "" || d.Buffer.Modified() {
		t.Fatal("image doc buffer must stay empty and unmodified")
	}
	if err := m.Save(d); !errors.Is(err, buffers.ErrImageReadOnly) {
		t.Fatalf("Save(image) err = %v, want ErrImageReadOnly", err)
	}
}

func TestImagePreviewTabAndSaveGuard(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)

	d := a.openPreviewRel("pic.png", nil)
	if d == nil || !d.IsImage || !d.Transient {
		t.Fatalf("pic.png should open as a transient image preview: %+v", d)
	}
	tt.Advance(150 * time.Millisecond)
	if _, ok := tt.Find("image-preview"); !ok {
		t.Fatalf("image element not found; texts %q", tt.Texts())
	}
	if a.imageSourceFor(d) == nil {
		t.Fatal("PNG bytes did not decode to an image source")
	}
	// SVG takes the same path.
	svg := a.openPreviewRel("img.svg", nil)
	if svg == nil || !svg.IsImage {
		t.Fatalf("img.svg should open as image: %+v", svg)
	}
	if a.imageSourceFor(svg) == nil {
		t.Fatal("SVG bytes did not decode to an image source")
	}
	// Ctrl+S path (saveDoc) must refuse and leave the file untouched.
	before, err := os.ReadFile(filepath.Join(dir, "img.svg"))
	if err != nil {
		t.Fatal(err)
	}
	a.SaveActive()
	after, err := os.ReadFile(filepath.Join(dir, "img.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("SaveActive rewrote the SVG bytes")
	}
	// Permanent open (double-click/Enter path) pins the preview tab.
	a.openRel("pic.png", nil, false)
	png2, ok := a.bufs.Get("pic.png")
	if !ok || png2.Transient {
		t.Fatalf("explicit open should pin pic.png: ok=%v transient=%v", ok, png2 != nil && png2.Transient)
	}
	_ = tt
}

func TestMarkdownPreviewToggleAndLiveText(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)

	d := a.openRel("note.md", nil, false)
	if d == nil {
		t.Fatal("openRel note.md nil")
	}
	// Unsaved edit: the preview shows the buffer snapshot, not disk.
	d.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "Unsavedmarker\n"})
	tt.Advance(150 * time.Millisecond)

	if !a.runCommandByID("editor.action.markdownPreview") {
		t.Fatal("markdownPreview command not registered")
	}
	if !a.mdPreview.Peek() {
		t.Fatal("mdPreview should be on after the command")
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("HelloTitle") {
		t.Errorf("preview missing heading; texts %q", tt.Texts())
	}
	if !tt.HasText("itemone") {
		t.Errorf("preview missing list item; texts %q", tt.Texts())
	}
	if !tt.HasText("Unsavedmarker") {
		t.Errorf("preview missing unsaved edit; texts %q", tt.Texts())
	}
	// Toggle back through the same command.
	if !a.runCommandByID("editor.action.markdownPreview") {
		t.Fatal("markdownPreview toggle-off failed")
	}
	if a.mdPreview.Peek() {
		t.Fatal("mdPreview should be off after the second command")
	}
	// Non-Markdown files refuse.
	a.openRel("main.go", nil, false)
	a.runCommandByID("editor.action.markdownPreview")
	if a.mdPreview.Peek() {
		t.Fatal("mdPreview must stay off for main.go")
	}
	_ = tt
}

func TestBreadcrumbsClickDirectoryAndFile(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	// Keep the tree collapsed so breadcrumb labels are unambiguous.
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(200 * time.Millisecond)

	// Directory segment: opens the files picker prefilled.
	if err := tt.Click("crumb:src/sub"); err != nil {
		t.Fatalf("click breadcrumb sub: %v (texts %q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("breadcrumb dir click should open the picker")
	}
	if got := a.pickerQuery.Peek(); got != "src/sub/" {
		t.Fatalf("picker query = %q, want src/sub/", got)
	}
	if mode := a.pickerMode.Peek(); mode != "files" {
		t.Fatalf("picker mode = %q, want files", mode)
	}
	a.closePicker()

	// File segment: opens the @ symbols mode.
	if err := tt.Click("crumb:src/sub/deep.go"); err != nil {
		t.Fatalf("click breadcrumb deep.go: %v (texts %q)", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("breadcrumb file click should open the picker")
	}
	if mode, _ := pickerModeAndQuery(a.pickerMode.Peek(), a.pickerQuery.Peek()); mode != "symbols" {
		t.Fatalf("picker mode = %q, want symbols", mode)
	}
	a.closePicker()
}

func TestRevealInExplorer(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	d := a.openRel("src/sub/deep.go", nil, false)
	if d == nil {
		t.Fatal("openRel deep.go nil")
	}
	tt.Advance(150 * time.Millisecond)
	a.sidebarVisible.Set(false)
	a.setActivity("git")
	a.treeOpen.Clear()
	a.treeRootOpen.Set(false)

	if !a.runCommandByID("workbench.action.revealInExplorer") {
		t.Fatal("reveal command not registered")
	}
	tt.Advance(200 * time.Millisecond)
	if a.activity.Peek() != "explorer" {
		t.Errorf("activity = %q, want explorer", a.activity.Peek())
	}
	if !a.sidebarVisible.Peek() {
		t.Error("sidebar should be visible after reveal")
	}
	if !a.treeRootOpen.Peek() {
		t.Error("tree root should be open after reveal")
	}
	if !a.treeOpen.Has("src") || !a.treeOpen.Has("src/sub") {
		t.Errorf("ancestors not expanded: src=%v src/sub=%v",
			a.treeOpen.Has("src"), a.treeOpen.Has("src/sub"))
	}
	if got := a.treeSel.Peek(); got != "src/sub/deep.go" {
		t.Errorf("treeSel = %q, want src/sub/deep.go", got)
	}
	// The reveal selection must not re-open the file as a preview.
	if a.activeRel.Peek() != "src/sub/deep.go" {
		t.Errorf("activeRel = %q", a.activeRel.Peek())
	}
	if d.Transient {
		t.Error("reveal turned the pinned tab into a preview")
	}
	if idx := a.visibleTreeIndex("src/sub/deep.go"); idx < 0 {
		t.Error("deep.go not in the visible flattened tree after reveal")
	}
}

func TestAltZFlipsPersistedSoftWrapOnce(t *testing.T) {
	settingsPath := tempSettingsFile(t)
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	if a.settingsFile != settingsPath {
		t.Fatalf("settings file = %q, want %q", a.settingsFile, settingsPath)
	}
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go nil")
	}
	tt.Advance(300 * time.Millisecond) // editor mounts and focuses

	before := a.effectiveSoftWrapOn()
	tt.Key(ui.Alt, ui.KeyZ)
	tt.Advance(100 * time.Millisecond)
	if a.effectiveSoftWrapOn() == before {
		t.Fatalf("Alt+Z did not flip the persisted wrap field (before=%v)", before)
	}
	if d.State.SoftWrap != a.effectiveSoftWrapOn() {
		t.Fatalf("State.SoftWrap=%v does not match effective %v",
			d.State.SoftWrap, a.effectiveSoftWrapOn())
	}
	// The flip persists to the settings file (debounced save, real clock;
	// the save timer is bg-counted and pollUntil pumps settleStep).
	if !pollUntil(tt, func() bool {
		st := loadSettings(settingsPath)
		return st.EditorSoftWrap != nil && *st.EditorSoftWrap == a.effectiveSoftWrapOn()
	}) {
		t.Fatal("Alt+Z flip never persisted to the settings file")
	}
	// A second press flips back: no drift, no double-flip sticking.
	tt.Key(ui.Alt, ui.KeyZ)
	tt.Advance(100 * time.Millisecond)
	if a.effectiveSoftWrapOn() != before {
		t.Fatalf("second Alt+Z: effective=%v, want back to %v",
			a.effectiveSoftWrapOn(), before)
	}
}

func TestPerformDeleteRecycleAndFallback(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	orig := recycleBin
	t.Cleanup(func() { recycleBin = orig })
	origConfirm := confirmPermanentDelete
	t.Cleanup(func() { confirmPermanentDelete = origConfirm })

	// Recycle success: the permanent remove never runs, so the file
	// stays (the stub stands in for the OS recycle).
	victim := "main.go"
	calls := 0
	var gotAbs string
	recycleBin = func(ctx context.Context, abs string, isDir bool) error {
		calls++
		gotAbs = abs
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}
	a.performDelete(victim, false, true)
	tt.Advance(100 * time.Millisecond)
	if calls != 1 {
		t.Fatalf("recycleBin calls = %d, want 1", calls)
	}
	if !strings.HasSuffix(gotAbs, "main.go") || filepath.Dir(gotAbs) != dir {
		t.Fatalf("recycleBin abs = %q, want under %q", gotAbs, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, victim)); err != nil {
		t.Fatalf("successful recycle must not permanently remove: %v", err)
	}

	// Recycle failure with explicit confirmation: only then is the
	// file permanently removed.
	recycleBin = func(context.Context, string, bool) error {
		return errors.New("boom")
	}
	confirmPermanentDelete = func(a *App, message string) bool { return true }
	a.performDelete(victim, false, true)
	if !pollUntil(tt, func() bool {
		_, err := os.Stat(filepath.Join(dir, victim))
		return os.IsNotExist(err)
	}) {
		t.Fatal("confirmed fallback remove should delete the file")
	}
}

func TestRecycleBinRealWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("recycle bin is Windows-only")
	}
	p := filepath.Join(t.TempDir(), "it's gone.txt")
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := recycleBin(context.Background(), p, false); err != nil {
		t.Fatalf("real recycleBin failed: %v", err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("file should be gone after recycle, stat err = %v", err)
	}
}
