package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// T-0084B regression tests: UI-thread blocking I/O elimination,
// watcher handle lifecycle, file-op watch locks, mermaid/image
// caches, save-chain races, first-open symbol race, tab reactivity.

// --- Fix 2: watcher collapsed-dir unwatch + handle lifecycle ---

func s1WatchApp(t *testing.T, dir string) *App {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.openProject(lt)
	if a.watcher == nil {
		t.Fatal("no watcher after openProject")
	}
	return a
}

func TestSyncWatchesUnwatchesCollapsedDirs(t *testing.T) {
	dir := writeWatchFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := s1WatchApp(t, dir)
	a.treeOpen.Add("sub")
	a.treeOpen.Add("sub/inner")
	a.syncWatches()
	if !a.watcher.watchedRel("sub") || !a.watcher.watchedRel("sub/inner") {
		t.Fatalf("expanded dirs not watched: sub=%v inner=%v",
			a.watcher.watchedRel("sub"), a.watcher.watchedRel("sub/inner"))
	}
	// Collapse both: syncWatches must REMOVE the OS watches (on
	// Windows the held ReadDirectoryChangesW handles block rename/
	// delete/checkout), while root stays watched forever.
	a.treeOpen.Delete("sub/inner")
	a.treeOpen.Delete("sub")
	a.syncWatches()
	if a.watcher.watchedRel("sub") || a.watcher.watchedRel("sub/inner") {
		t.Error("collapsed dirs still watched, want unwatched")
	}
	if !a.watcher.watchedRel(".") {
		t.Error("project root must always stay watched")
	}
}

func TestUnwatchSubtreeBeforeRenameAndDelete(t *testing.T) {
	dir := writeWatchFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "sub", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := s1WatchApp(t, dir)
	a.treeOpen.Add("sub")
	a.treeOpen.Add("sub/inner")
	a.syncWatches()
	if !a.watcher.watchedRel("sub/inner") {
		t.Fatal("precondition: sub/inner watched")
	}
	// unwatchSubtree drops rel + descendants, keeps root.
	a.watcher.unwatchSubtree("sub")
	if a.watcher.watchedRel("sub") || a.watcher.watchedRel("sub/inner") {
		t.Error("unwatchSubtree kept sub watches")
	}
	if !a.watcher.watchedRel(".") {
		t.Error("unwatchSubtree must not drop root for a sub rel")
	}

	// Rename through the production prompt path (promptRename
	// unwatches first): on Windows this rename failed with
	// Access is denied while the watch handle was held.
	a.treeOpen.Add("sub")
	a.syncWatches()
	a.promptRename(workspace.Node{Rel: "sub", Name: "sub", IsDir: true})
	a.promptInput.Set("renamed")
	a.submitPrompt()
	if _, err := os.Stat(filepath.Join(dir, "renamed")); err != nil {
		t.Fatalf("rename via promptRename failed: %v", err)
	}
	if a.watcher.watchedRel("sub") {
		t.Error("rename left sub watched")
	}

	// Delete an expanded dir through performDelete (unwatches on
	// the UI thread before Remove; isLocal=false skips Recycle Bin):
	// dir gone, watch gone.
	if err := os.MkdirAll(filepath.Join(dir, "gone"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.treeOpen.Add("gone")
	a.syncWatches()
	if !a.watcher.watchedRel("gone") {
		t.Fatal("precondition: gone watched")
	}
	a.performDelete("gone", true, false)
	if _, err := os.Stat(filepath.Join(dir, "gone")); !os.IsNotExist(err) {
		t.Fatalf("delete left dir behind (stat err=%v)", err)
	}
	if a.watcher.watchedRel("gone") {
		t.Error("delete left gone watched")
	}
}

func TestLocalWatcherLoopClosesHandleOnCtxDone(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	proj := workspace.NewProject(lt)
	lw := a.startLocalWatcher(context.Background(), lt, proj, buffers.NewManager(lt), nil)
	if lw == nil {
		t.Fatal("startLocalWatcher nil")
	}
	ctx, cancel := context.WithCancel(context.Background())
	go lw.loop(ctx)
	cancel()
	// After ctx.Done the loop must Close the fsnotify watcher:
	// Add on a closed watcher errors, on a live one it succeeds.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := lw.w.Add(dir); err != nil {
			return // closed: handle released
		}
		_ = lw.w.Remove(dir)
		if time.Now().After(deadline) {
			t.Fatal("watcher handle still open after ctx cancel (loop leak)")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// --- Fix 4: mermaid + image caches ---

func TestMermaidImageSourceCacheHitAndBound(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	a.themeMode.Set("dark") // forced mode: effectiveDark needs no window
	src := "flowchart LR\n  A[Alpha] --> B[Beta]\n"
	// Sentinel: pre-seed the exact production key with impossible
	// dimensions. A cache hit returns them verbatim; a re-render
	// through pele could never produce 12345x999.
	key := mermaidCacheKey(a.effectiveDark(), a.effectivePreviewMermaid(), src) + "/w640"
	a.mermaidCache = map[string]mermaidCacheEntry{
		key: {width: 12345, height: 999},
	}
	_, w, h, err := a.mermaidImageSource(src)
	if err != nil || w != 12345 || h != 999 {
		t.Fatalf("identical source/theme/width must hit cache: w=%v h=%v err=%v", w, h, err)
	}
	if len(a.mermaidCache) != 1 {
		t.Fatalf("cache hit grew cache to %d entries, want 1", len(a.mermaidCache))
	}
	// Bound: 70 more distinct diagrams never exceed 64 entries.
	for i := range 70 {
		s := fmt.Sprintf("flowchart LR\n  A[Node %d] --> B\n", i)
		if _, _, _, err := a.mermaidImageSource(s); err != nil {
			t.Fatalf("diagram %d: %v", i, err)
		}
		if len(a.mermaidCache) > 64 {
			t.Fatalf("mermaid cache grew to %d entries, cap 64", len(a.mermaidCache))
		}
	}
}

func TestImageCacheProjectIsolationBoundAndEvictOnClose(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	png := []byte{0x89, 'P', 'N', 'G'}
	mk := func(proj string) *buffers.Doc {
		a.projectKey = proj
		return &buffers.Doc{Rel: "logo.png", IsImage: true, ImageData: png}
	}
	// Same rel + same bytes under two projects: two entries, no
	// cross-project collision.
	a.imageSourceFor(mk("projA"))
	a.imageSourceFor(mk("projB"))
	if len(a.imageCache) != 2 {
		t.Fatalf("cross-project same-rel images collided: %d entries, want 2", len(a.imageCache))
	}
	// Same project + same bytes: cache hit, no new entry.
	a.imageSourceFor(mk("projA"))
	if len(a.imageCache) != 2 {
		t.Fatalf("identical re-decode grew cache to %d, want 2", len(a.imageCache))
	}
	// Bound: 40 more distinct byte versions stay <= 32 entries.
	for i := range 40 {
		d := &buffers.Doc{Rel: fmt.Sprintf("img%d.png", i), IsImage: true,
			ImageData: []byte(fmt.Sprintf("bytes-%d", i))}
		a.imageSourceFor(d)
		if len(a.imageCache) > maxDecodedImages {
			t.Fatalf("image cache grew to %d, cap %d", len(a.imageCache), maxDecodedImages)
		}
	}
	// Eviction helper drops one rel across projects.
	a.evictImageCacheRel("logo.png")
	for k := range a.imageCache {
		if k.rel == "logo.png" {
			t.Errorf("evictImageCacheRel kept key %+v", k)
		}
	}
	// closeDocNow evicts the closed doc's decoded image.
	dir := writeViewsFixture(t)
	a2, _ := openViewsApp(t, dir)
	d := a2.openPreviewRel("pic.png", nil)
	if d == nil {
		t.Fatal("pic.png did not open")
	}
	if a2.imageSourceFor(d) == nil {
		t.Fatal("pic.png did not decode")
	}
	a2.closeDocNow("pic.png")
	for k := range a2.imageCache {
		if k.rel == "pic.png" {
			t.Errorf("closeDocNow kept decoded image for pic.png: %+v", k)
		}
	}
}

// --- Fix 5 (save chain): IsBinary guard + bundle-plain error ---

func TestSaveDocModeSkipsBinary(t *testing.T) {
	dir := t.TempDir()
	bin := []byte{0x00, 0x01, 0x02, 0x00, 'x'}
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	d := a.openRel("data.bin", nil, false)
	if d == nil || !d.IsBinary {
		t.Fatalf("data.bin should open binary: %+v", d)
	}
	if a.saveDocMode(d, false) {
		t.Error("saveDocMode must refuse IsBinary docs")
	}
	if a.saveDocMode(d, true) {
		t.Error("saveDocMode(force) must still refuse IsBinary docs")
	}
	after, err := os.ReadFile(filepath.Join(dir, "data.bin"))
	if err != nil || string(after) != string(bin) {
		t.Fatalf("binary file changed on disk: %v %q", err, after)
	}
	found := false
	for _, m := range toasts {
		if strings.Contains(m, "binary") {
			found = true
		}
	}
	if !found {
		t.Errorf("no binary refusal toast, got %v", toasts)
	}
}

func TestSaveDocBundlePlainSurfacesError(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	b := &projectBundle{
		desc: RecentProject{Kind: "local", Path: dir},
		bufs: buffers.NewManager(&failWriteTransport{lt}),
	}
	d, err := b.bufs.Open("top.go")
	if err != nil {
		t.Fatal(err)
	}
	a.saveDocBundlePlain(b, d)
	found := false
	for _, m := range toasts {
		if strings.Contains(m, "save (") && strings.Contains(m, "boom write") {
			found = true
		}
	}
	if !found {
		t.Fatalf("bundle save error swallowed silently; toasts=%v", toasts)
	}
}

// --- Fix 5 (save chain, gopls): closed mid-chain, late apply, recheck ---

func s1ChainFixture(t *testing.T) (*App, *ui.Tester, *buffers.Doc, string) {
	t.Helper()
	skipIfShort(t)
	skipIfNoGopls(t)
	a, tt, dir := openMissingImportFixture(t)
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("main.go did not open")
	}
	tru := true
	a.settings.FormatOnSave = &tru
	return a, tt, doc, dir
}

// Close the doc while the async save chain is in flight: finish()
// must skip the write entirely (pre-fix it saved the closed doc).
func TestSaveChainClosedMidChainSkipsWrite(t *testing.T) {
	a, tt, doc, dir := s1ChainFixture(t)
	doc.Buffer.Set("package main\n\nfunc main() {}\n\n// chain-closed-marker\n")
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc refused")
	}
	// Close before any tester pump: the chain's apply/finish
	// postRuns stay queued behind this close.
	a.closeDocNow("main.go")
	if !pollWall(tt, 15*time.Second, func() bool { return !a.saveChainInFlight[doc] }) {
		t.Fatal("save chain never finished")
	}
	if diskContains(dir, "main.go", "chain-closed-marker") {
		t.Error("closed-mid-chain doc was written to disk")
	}
}

// Shrink the step timeout and never pump the tester while the chain
// runs: the applyEdits handoff times out (aborted), finish plain-
// saves the user's text, and the late queued apply must NOT format
// the buffer afterwards.
func TestSaveChainLateApplyAfterTimeoutDoesNotEdit(t *testing.T) {
	a, tt, doc, dir := s1ChainFixture(t)
	old := saveStepTimeout
	saveStepTimeout = 300 * time.Millisecond
	defer func() { saveStepTimeout = old }()
	unformatted := "package main\n\nfunc  main( ) {}\n"
	doc.Buffer.Set(unformatted)
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc refused")
	}
	// Let the chain time out against the unpumped tester queue.
	time.Sleep(1200 * time.Millisecond)
	if !pollWall(tt, 15*time.Second, func() bool { return !a.saveChainInFlight[doc] }) {
		t.Fatal("save chain never finished")
	}
	tt.Advance(200 * time.Millisecond)
	if got := doc.Buffer.String(); got != unformatted {
		t.Fatalf("late applyEdits edited buffer after timeout: %q", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != unformatted {
		t.Fatalf("disk = %q, want the plain-saved unformatted buffer", b)
	}
}

// External change lands while the chain is in flight: finish() must
// re-run CheckSaveConflict (dialog stubbed to Cancel here) instead
// of blindly overwriting the newer disk text.
func TestSaveChainFinishRechecksConflict(t *testing.T) {
	a, tt, doc, dir := s1ChainFixture(t)
	var asked atomic.Int64
	a.saveConflictDialog = func(string) int {
		asked.Add(1)
		return saveConflictCancel
	}
	doc.Buffer.Set("package main\n\nfunc main() {}\n\n// local-chain-edit\n")
	if !a.saveDoc(doc) {
		t.Fatal("saveDoc refused")
	}
	// External write after the chain head check, before finish.
	external := "package main\n\n// external-writer-won\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	if !pollWall(tt, 15*time.Second, func() bool { return !a.saveChainInFlight[doc] }) {
		t.Fatal("save chain never finished")
	}
	if asked.Load() == 0 {
		t.Error("finish() never re-checked the save conflict (no dialog)")
	}
	b, err := os.ReadFile(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != external {
		t.Fatalf("finish() overwrote external disk text: %q", b)
	}
	if !doc.Buffer.Modified() {
		t.Error("cancelled finish should leave the buffer dirty")
	}
}

// --- Fix 5: first-open Track-before-fetch + tabs reactivity ---

// The breadcrumb fetch spawned by wireEditor must run against an
// already-tracked doc: the seam waits for the sync loop to sync the
// doc's version (only possible when tracked) before answering.
func TestOpenRelFirstOpenSymbolsObserveTrackedDoc(t *testing.T) {
	skipIfShort(t)
	skipIfNoGopls(t)
	dir := writeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	var synced atomic.Bool
	a.symbolSource = func(ctx context.Context, uri string) ([]lsp.Symbol, error) {
		d, ok := a.bufs.ByURI(uri)
		if !ok {
			return nil, fmt.Errorf("seam: doc not open for %s", uri)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if a.lspm.WaitSynced(cctx, uri, d.Buffer.Version()) {
			synced.Store(true)
		}
		return []lsp.Symbol{{Name: "FirstOpenSym", Line: 0, EndLine: 1}}, nil
	}
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("openRel main.go nil")
	}
	if !pollWall(tt, 30*time.Second, func() bool { return len(a.docSyms["main.go"]) == 1 }) {
		t.Fatalf("first-open symbols never cached: %v (synced=%v)", a.docSyms, synced.Load())
	}
	if !synced.Load() {
		t.Error("symbol fetch ran before the doc was tracked+synced (first-open race)")
	}
}

func TestPinEditedPreviewNotifiesTabs(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openPreviewRel("note.md", nil)
	if doc == nil || !doc.Transient {
		t.Fatalf("note.md should open transient: %+v", doc)
	}
	var fires atomic.Int64
	ui.WatchFunc(func() []*buffers.Doc { return a.tabs.Get() },
		func(v, prev []*buffers.Doc) { fires.Add(1) }, nil)
	tt.Advance(100 * time.Millisecond)
	base := fires.Load()
	a.pinEditedPreview(doc)
	if doc.Transient {
		t.Fatal("pinEditedPreview did not pin")
	}
	tt.Advance(100 * time.Millisecond)
	if fires.Load() <= base {
		t.Error("pinEditedPreview did not notify tabs signal (tab chip would stay italic)")
	}
}

func TestReloadConflictNotifiesTabs(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	doc := a.openRel("note.md", nil, false)
	if doc == nil {
		t.Fatal("note.md did not open")
	}
	end := len(doc.Buffer.String())
	doc.Buffer.Edit(editor.Edit{Start: end, End: end, Text: "\nlocal dirty edit\n"})
	var fires atomic.Int64
	ui.WatchFunc(func() []*buffers.Doc { return a.tabs.Get() },
		func(v, prev []*buffers.Doc) { fires.Add(1) }, nil)
	tt.Advance(100 * time.Millisecond)
	base := fires.Load()
	// External change + one poll round flags ReloadConflict.
	p := filepath.Join(dir, "note.md")
	if err := os.WriteFile(p, []byte("# HelloTitle\n\n- external change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.pollExternalOnce(a.bufs, a.activeBundle)
	if !pollUntil(tt, func() bool { return doc.Conflict }) {
		t.Fatal("dirty doc never flagged conflict")
	}
	tt.Advance(100 * time.Millisecond)
	if fires.Load() <= base {
		t.Error("ReloadConflict did not notify tabs signal (conflict badge invisible)")
	}
}

// --- Fix 1: refreshGit batch path is async + single-flight ---

func TestAttachBaseAsyncAndSingleFlight(t *testing.T) {
	a, tt, _ := openBlameApp(t)
	d := a.openRel("blame.go", nil, false)
	if d == nil || d.State.DiffBase == nil {
		t.Fatal("precondition: first-open DiffBase installed")
	}
	// Single-flight: second claim for the same key is refused.
	k := baseFlightKey{bundle: a.activeBundle, rel: "blame.go", gen: 7}
	if !a.claimBaseFlight(k) {
		t.Fatal("first flight claim refused")
	}
	if a.claimBaseFlight(k) {
		t.Error("duplicate flight claim accepted (would spawn duplicate git show)")
	}
	a.releaseBaseFlight(k)
	if !a.claimBaseFlight(k) {
		t.Error("claim after release refused")
	}
	a.releaseBaseFlight(k)
	// Batch path: clear the base, refreshGit must reinstall it via
	// the async path (poll, not same-tick guarantee).
	d.State.DiffBase = nil
	a.refreshGit()
	if !pollUntil(tt, func() bool { return d.State.DiffBase != nil }) {
		t.Fatal("refreshGit async attach never installed DiffBase")
	}
}

// --- Fix 6 (session): quiet restore open ---

func TestOpenRelModeQuietMissingFile(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	var toasts []string
	a.toast = func(m string) { toasts = append(toasts, m) }
	if d := a.openRelMode("missing.go", nil, false, true); d != nil {
		t.Fatalf("quiet open of missing file = %v, want nil", d)
	}
	if len(toasts) != 0 {
		t.Errorf("quiet restore open toast on missing file: %v", toasts)
	}
	if d := a.openRel("missing.go", nil, false); d != nil {
		t.Fatalf("loud open of missing file = %v, want nil", d)
	}
	if len(toasts) == 0 {
		t.Error("non-quiet open of missing file must toast the error")
	}
}
