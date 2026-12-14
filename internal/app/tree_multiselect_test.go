package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func multiFixture(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	return openBatch20App(t, map[string]string{
		"a.txt":     "a\n",
		"b.txt":     "b\n",
		"c.txt":     "c\n",
		"dir/d.txt": "d\n",
		"dir/e.txt": "e\n",
	})
}

func clickRow(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
	}
	tt.Advance(80 * time.Millisecond)
}

func clickRowMods(t *testing.T, tt *ui.Tester, label string, mods ui.Modifiers) {
	t.Helper()
	tt.HoldModifiers(mods)
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
	}
	tt.HoldModifiers(0)
	tt.Advance(80 * time.Millisecond)
}

func treeMultiSet(t *testing.T, a *App) []string {
	t.Helper()
	out := a.treeMulti.PeekKeys()
	slices.Sort(out)
	return out
}

func wantTreeMulti(t *testing.T, a *App, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := treeMultiSet(t, a); !slices.Equal(got, want) {
		t.Fatalf("treeMulti = %q, want %q (sel=%q anchor=%q)", got, want, a.treeSel.Peek(), a.treeAnchor)
	}
}

// Plain click resets the selection and previews; Cmd/Ctrl clicks toggle
// rows in and out without opening them.
func TestTreeMultiSelectToggleAndPlainReset(t *testing.T) {
	a, tt, _ := multiFixture(t)

	clickRow(t, tt, "a.txt")
	wantTreeMulti(t, a, "a.txt")
	d, ok := a.bufs.Get("a.txt")
	if !ok || !d.Transient {
		t.Fatalf("plain click should preview a.txt transiently: ok=%v doc=%+v", ok, d)
	}

	clickRowMods(t, tt, "b.txt", ui.Cmd)
	wantTreeMulti(t, a, "a.txt", "b.txt")
	if got := a.treeSel.Peek(); got != "b.txt" {
		t.Fatalf("treeSel = %q after Cmd-click, want b.txt", got)
	}
	if a.treeAnchor != "b.txt" {
		t.Fatalf("treeAnchor = %q after Cmd-click, want b.txt", a.treeAnchor)
	}
	if _, ok := a.bufs.Get("b.txt"); ok {
		t.Fatal("Cmd-click must not open b.txt")
	}

	clickRowMods(t, tt, "a.txt", ui.Cmd)
	wantTreeMulti(t, a, "b.txt")

	clickRow(t, tt, "c.txt")
	wantTreeMulti(t, a, "c.txt")
	if _, ok := a.bufs.Get("c.txt"); !ok {
		t.Fatal("plain click should preview c.txt")
	}
}

// Shift-click extends the visible range from the anchor without
// toggling folders or previewing the endpoint file; Esc collapses
// the selection back to the current row.
func TestTreeMultiSelectShiftRangeAndEscape(t *testing.T) {
	a, tt, _ := multiFixture(t)

	clickRow(t, tt, "dir")
	if !a.treeOpen.Has("dir") {
		t.Fatalf("plain folder click did not expand; texts=%q", tt.Texts())
	}
	clickRow(t, tt, "a.txt")
	clickRowMods(t, tt, "c.txt", ui.Shift)
	wantTreeMulti(t, a, "a.txt", "b.txt", "c.txt")
	if a.treeAnchor != "a.txt" {
		t.Fatalf("treeAnchor = %q after Shift-click, want a.txt", a.treeAnchor)
	}
	if _, ok := a.bufs.Get("c.txt"); ok {
		t.Fatal("Shift-click must not open c.txt")
	}

	// Extending onto the folder selects the rows between without
	// folding it (folders sort before files, so the range reaches
	// the folder's visible children).
	clickRowMods(t, tt, "dir", ui.Shift)
	wantTreeMulti(t, a, "a.txt", "dir", "dir/d.txt", "dir/e.txt")
	if !a.treeOpen.Has("dir") || !tt.HasExactText("d.txt") {
		t.Fatal("Shift-click must not toggle the folder")
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(80 * time.Millisecond)
	wantTreeMulti(t, a, "dir")
}

// Collapsing a folder prunes its children from the selection, whether
// by the row click or by the chevron.
func TestTreeMultiSelectPruneOnCollapse(t *testing.T) {
	a, tt, _ := multiFixture(t)

	clickRow(t, tt, "dir")
	clickRow(t, tt, "d.txt")
	clickRowMods(t, tt, "e.txt", ui.Cmd)
	wantTreeMulti(t, a, "dir/d.txt", "dir/e.txt")

	clickRow(t, tt, "dir") // collapse by row click
	if a.treeOpen.Has("dir") {
		t.Fatal("row re-click did not collapse dir")
	}
	wantTreeMulti(t, a, "dir")

	clickRow(t, tt, "dir") // expand again
	clickRowMods(t, tt, "d.txt", ui.Cmd)
	wantTreeMulti(t, a, "dir", "dir/d.txt")
	rect, ok := tt.Find("dir")
	if !ok {
		t.Fatalf("dir row not found; texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: rect.X + 16, Y: rect.Y + rect.H/2})
	tt.Advance(80 * time.Millisecond)
	if a.treeOpen.Has("dir") {
		t.Fatal("chevron click did not collapse dir")
	}
	wantTreeMulti(t, a, "dir")
}

// A second click on the previewed file still pins it.
func TestTreeMultiSelectDoubleClickStillPins(t *testing.T) {
	a, tt, _ := multiFixture(t)

	clickRow(t, tt, "a.txt")
	d, ok := a.bufs.Get("a.txt")
	if !ok || !d.Transient {
		t.Fatalf("first click should preview transiently: %+v", d)
	}
	clickRow(t, tt, "a.txt")
	d, _ = a.bufs.Get("a.txt")
	if d == nil || d.Transient {
		t.Fatalf("second click should pin the preview: %+v", d)
	}
}

// F2 renames only the current row, never the whole selection.
func TestTreeMultiSelectF2RenamesCurrentOnly(t *testing.T) {
	a, tt, _ := multiFixture(t)

	clickRow(t, tt, "a.txt")
	clickRowMods(t, tt, "b.txt", ui.Cmd)
	wantTreeMulti(t, a, "a.txt", "b.txt")

	tt.Key(0, ui.KeyF2)
	tt.Advance(80 * time.Millisecond)
	if got := a.treeRenameRel.Peek(); got != "b.txt" {
		t.Fatalf("F2 renamed %q, want current row b.txt", got)
	}
	a.cancelTreeRename()
}

// The context menu offers Rename only on the anchor row and deletes
// the whole selection from any selected row.
func TestTreeMultiSelectContextMenu(t *testing.T) {
	a, tt, _ := multiFixture(t)

	clickRow(t, tt, "a.txt")
	clickRowMods(t, tt, "b.txt", ui.Cmd) // anchor and current row

	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	tt.Advance(50 * time.Millisecond)
	for _, item := range menu {
		if strings.HasPrefix(item, "Rename") {
			t.Fatalf("non-anchor menu must not offer Rename: %q", menu)
		}
	}
	if !slices.Contains(menu, "Delete 2 Items") {
		t.Fatalf("selected-row menu = %q, want Delete 2 Items", menu)
	}
	wantTreeMulti(t, a, "a.txt", "b.txt")

	if err := tt.RightClick("b.txt"); err != nil {
		t.Fatal(err)
	}
	menu = tt.Menu()
	tt.Advance(50 * time.Millisecond)
	hasRename := false
	for _, item := range menu {
		if strings.HasPrefix(item, "Rename") {
			hasRename = true
		}
	}
	if !hasRename {
		t.Fatalf("anchor-row menu = %q, want Rename", menu)
	}
}

// stubDeleteWorld replaces the recycle seam with a real delete and
// captures confirmations and toasts.
func stubDeleteWorld(t *testing.T, a *App, confirm bool) (*[]string, *[]string, *int) {
	t.Helper()
	origRecycle := recycleBin
	t.Cleanup(func() { recycleBin = origRecycle })
	origConfirm := confirmPermanentDelete
	t.Cleanup(func() { confirmPermanentDelete = origConfirm })
	origDialog := a.confirmDialog
	t.Cleanup(func() { a.confirmDialog = origDialog })
	origToast := a.toast
	t.Cleanup(func() { a.toast = origToast })

	confirms := &[]string{}
	toasts := &[]string{}
	calls := new(int)
	recycleBin = func(_ context.Context, abs string, _ bool) error {
		*calls++
		return os.RemoveAll(abs)
	}
	confirmPermanentDelete = func(*App, string) bool { return false }
	a.confirmDialog = func(message string, _ string) bool {
		*confirms = append(*confirms, message)
		return confirm
	}
	a.toast = func(msg string) { *toasts = append(*toasts, msg) }
	return confirms, toasts, calls
}

func fileGone(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	return os.IsNotExist(err)
}

func fileThere(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// Delete key on a multi-selection asks once and removes every row.
func TestTreeMultiDeleteOneConfirm(t *testing.T) {
	a, tt, dir := multiFixture(t)
	confirms, _, calls := stubDeleteWorld(t, a, true)

	clickRow(t, tt, "a.txt")
	clickRowMods(t, tt, "b.txt", ui.Cmd)
	tt.Key(0, ui.KeyDelete)
	waitFor(t, "a.txt and b.txt deleted", func() bool {
		tt.Advance(50 * time.Millisecond)
		return fileGone(dir, "a.txt") && fileGone(dir, "b.txt") && a.treeMulti.PeekLen() == 0
	})
	if len(*confirms) != 1 || !strings.Contains((*confirms)[0], "Delete 2 selected items?") {
		t.Fatalf("confirms = %q, want one Delete 2 selected items?", *confirms)
	}
	wantCalls := 0
	if runtime.GOOS == "windows" {
		wantCalls = 2
	}
	if *calls != wantCalls {
		t.Fatalf("recycle calls = %d, want %d (recycle is Windows-only)", *calls, wantCalls)
	}
	if !fileThere(dir, "c.txt") {
		t.Fatal("unselected c.txt must stay")
	}
	wantTreeMulti(t, a)
}

// Cancelling the batch confirmation keeps every selected item.
func TestTreeMultiDeleteCancelKeepsAll(t *testing.T) {
	a, _, dir := multiFixture(t)
	confirms, _, _ := stubDeleteWorld(t, a, false)

	a.treeMulti.Replace("a.txt", "b.txt")
	a.treeSel.Set("a.txt")
	a.treeAnchor = "a.txt"
	a.deleteSelected()

	if len(*confirms) != 1 || !strings.Contains((*confirms)[0], "Delete 2 selected items?") {
		t.Fatalf("confirms = %q", *confirms)
	}
	if !fileThere(dir, "a.txt") || !fileThere(dir, "b.txt") {
		t.Fatal("cancelled batch delete must keep all items")
	}
	wantTreeMulti(t, a, "a.txt", "b.txt")
}

type failRemoveTransport struct {
	transport.Transport
	failRel string
}

func (f *failRemoveTransport) Remove(ctx context.Context, rel string) error {
	if rel == f.failRel {
		return errors.New("remove refused")
	}
	return f.Transport.Remove(ctx, rel)
}

// LookPath reports no remote trash tools so the wrapped transport falls
// back to Remove; the wrapper is not *Local, so deletes otherwise take
// the remote trash path.
func (f *failRemoveTransport) LookPath(string) bool { return false }

// A failing item stays put and selected; the rest are deleted and a
// single summary toast reports the outcome.
func TestTreeMultiDeleteFailureSummary(t *testing.T) {
	a, tt, dir := multiFixture(t)
	_, toasts, _ := stubDeleteWorld(t, a, true)
	// No gio/trash-put on the wrapped transport: removeForDelete falls
	// back to Remove, where b.txt fails.
	a.proj.T = &failRemoveTransport{Transport: a.proj.T, failRel: "b.txt"}

	a.treeMulti.Replace("a.txt", "b.txt", "c.txt")
	a.treeSel.Set("a.txt")
	a.treeAnchor = "a.txt"
	a.deleteSelected()

	summary := ""
	waitFor(t, "a.txt and c.txt deleted with summary", func() bool {
		tt.Advance(50 * time.Millisecond)
		for _, msg := range *toasts {
			if strings.Contains(msg, "Deleted 2 of 3 items") {
				summary = msg
			}
		}
		return summary != "" && fileGone(dir, "a.txt") && fileGone(dir, "c.txt")
	})
	if !fileThere(dir, "b.txt") {
		t.Fatal("failed item b.txt must stay")
	}
	for _, msg := range *toasts {
		if strings.Contains(msg, "Deleted 2 of 3 items") {
			summary = msg
		}
	}
	if summary == "" || !strings.Contains(summary, "b.txt") {
		t.Fatalf("toasts = %q, want one summary naming b.txt", *toasts)
	}
	wantTreeMulti(t, a, "b.txt")
}

// A folder and a file delete together under one confirmation that
// warns about folder contents.
func TestTreeMultiDeleteDirAndFile(t *testing.T) {
	a, tt, dir := multiFixture(t)
	confirms, _, _ := stubDeleteWorld(t, a, true)

	a.treeMulti.Replace("a.txt", "dir")
	a.treeSel.Set("dir")
	a.treeAnchor = "dir"
	a.deleteSelected()

	waitFor(t, "dir and a.txt deleted", func() bool {
		tt.Advance(50 * time.Millisecond)
		return fileGone(dir, "dir") && fileGone(dir, "a.txt")
	})
	if len(*confirms) != 1 || !strings.Contains((*confirms)[0], "Delete 2 selected items?") ||
		!strings.Contains((*confirms)[0], "contents") {
		t.Fatalf("confirms = %q, want folder-contents warning", *confirms)
	}
}

// Children of a selected folder are covered by the folder itself.
func TestTreeMultiUncoveredNodes(t *testing.T) {
	nodes := []workspace.Node{
		{Rel: "dir/d.txt"},
		{Rel: "dir", IsDir: true},
		{Rel: "a.txt"},
	}
	got := uncoveredTreeNodes(nodes)
	var rels []string
	for _, n := range got {
		rels = append(rels, n.Rel)
	}
	if !slices.Equal(rels, []string{"a.txt", "dir"}) {
		t.Fatalf("uncovered = %q, want [a.txt dir]", rels)
	}
}

// Switching projects drops the other project's selection; switching
// back restores this project's own.
func TestTreeMultiProjectSwitchClearsForeign(t *testing.T) {
	a, tt, _ := multiFixture(t)
	other := bundleProjDir(t, "other", map[string]string{"z.txt": "z\n"})

	clickRow(t, tt, "a.txt")
	clickRowMods(t, tt, "b.txt", ui.Cmd)
	wantTreeMulti(t, a, "a.txt", "b.txt")

	openBundleDir(t, a, other)
	tt.Advance(100 * time.Millisecond)
	if got := treeMultiSet(t, a); len(got) != 0 {
		t.Fatalf("treeMulti after switch = %q, want empty", got)
	}
	if a.treeAnchor != "" {
		t.Fatalf("treeAnchor after switch = %q, want empty", a.treeAnchor)
	}
}
