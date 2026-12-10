package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// T-0061 bundle tests: park/activate retention, cold dedup, LRU
// eviction, close semantics, remote park/reconnect paths, capsule
// UI at wide/narrow widths, shortcut activation, and the
// OpenProjects/ActiveProject persistence round trip.

// bundleProjDir makes a project dir with a deterministic base name
// (capsule labels are directory bases).
func bundleProjDir(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	root := filepath.Join(tempDirRetry(t), name)
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func openBundleDir(t *testing.T, a *App, dir string) *projectBundle {
	t.Helper()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.openProject(lt)
	if a.activeBundle == nil {
		t.Fatal("openProject left no active bundle")
	}
	return a.activeBundle
}

func newBundleTesterApp(t *testing.T, width int) (*App, *ui.Tester) {
	t.Helper()
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, float32(width), 800)
	tt.Advance(100 * time.Millisecond)
	return a, tt
}

// 1. Park/activate retention: same bufs/transport/lspm objects,
// dirty text, tabs, tree state and the git snapshot pointer all
// survive A -> B -> A, with no discard confirm on the switch.
func TestBundleParkActivateRetainsState(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := writeGitFixture(t)
	if err := os.MkdirAll(filepath.Join(dirA, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "sub", "x.go"), []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bA := openBundleDir(t, a, dirA)
	if !pollUntil(tt, func() bool {
		st := a.gitState.status.Peek()
		return st != nil && !st.NotRepo
	}) {
		t.Fatalf("git status for A never arrived: %+v", a.gitState.status.Peek())
	}
	doc := a.openRel("main.go", nil, false)
	if doc == nil {
		t.Fatal("main.go did not open")
	}
	doc.Buffer.Set("dirty A\npackage main\n")
	if !doc.Buffer.Modified() {
		t.Fatal("buffer not modified after Set")
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("expand sub: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if !a.treeOpen.PeekHas("sub") {
		t.Fatal("sub did not expand via tree click")
	}
	a.treeSel.Set("untracked.go")
	a.search.query.Set("dirty")
	a.search.ran.Set(true)
	a.search.results.Set([]searchHit{{ID: "h1", Rel: "main.go", Line: 1, Text: "x"}})
	stA := a.gitState.status.Peek()
	bufsA, tA, lspmA := a.bufs, a.proj.T, a.lspm
	wantActive := a.activeRel.Peek()

	// Switches go through postRun so signal flushes land inside the
	// tester's UI context (the tree's folder-icon bindings need it).
	runInApp := func(fn func()) {
		a.postRun(fn)
		tt.Advance(50 * time.Millisecond)
	}
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	runInApp(func() { openBundleDir(t, a, dirB) })
	if a.activeBundle == bA {
		t.Fatal("B did not become active")
	}

	// Capsule-style switch: no settle confirm may fire.
	var confirms int
	a.confirmDialog = func(string, string) bool { confirms++; return false }
	runInApp(func() { a.activateBundleByKey(bA.key) })
	if confirms != 0 {
		t.Fatalf("activate fired %d discard confirms, want 0", confirms)
	}
	if a.activeBundle != bA {
		t.Fatal("A bundle not reactivated")
	}
	if a.bufs != bufsA || a.proj.T != tA || a.lspm != lspmA {
		t.Fatal("park/activate replaced bufs/transport/lspm objects")
	}
	d2, ok := a.bufs.Get("main.go")
	if !ok || d2 != doc {
		t.Fatal("doc object not retained across park")
	}
	if !d2.Buffer.Modified() || d2.Buffer.String() != "dirty A\npackage main\n" {
		t.Fatalf("dirty text lost: modified=%v text=%q", d2.Buffer.Modified(), d2.Buffer.String())
	}
	foundTab := false
	for _, d := range a.tabs.Peek() {
		if d == doc {
			foundTab = true
		}
	}
	if !foundTab {
		t.Fatal("tabs signal does not contain the retained doc")
	}
	if a.activeRel.Peek() != wantActive {
		t.Fatalf("activeRel = %q, want %q", a.activeRel.Peek(), wantActive)
	}
	if !a.treeOpen.PeekHas("sub") {
		t.Fatal("treeOpen snapshot lost the expanded dir")
	}
	if a.treeSel.Peek() != "untracked.go" {
		t.Fatalf("treeSel = %q, want untracked.go", a.treeSel.Peek())
	}
	if a.search.query.Peek() != "dirty" || !a.search.ran.Peek() || len(a.search.results.Peek()) != 1 {
		t.Fatalf("search snapshot lost: q=%q ran=%v results=%d",
			a.search.query.Peek(), a.search.ran.Peek(), len(a.search.results.Peek()))
	}
	if a.gitState.status.Peek() != stA {
		t.Fatal("gitStatus is not A's parked snapshot pointer")
	}
	// Tear down now rather than in cleanup: this test registers
	// the app cleanup before the fixture tempdir cleanup, so LIFO
	// removes the tempdir first — and with attachBase synchronous
	// (batch 21) gopls now has real time to start and hold the
	// fixture dir, which the removal retry then races. Destroying
	// here closes watcher/servers (Close waits for exit) before
	// any tempdir removal runs; the registered cleanups re-run
	// both calls harmlessly.
	a.destroyAllBundles()
	a.closeWatcher()
}

// 2. Cold dedup: reopening a live bundle's root activates it
// instead of rebuilding; persisted order is first-open order.
func TestBundleColdDedupActivatesExisting(t *testing.T) {
	a, _ := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(dirA)
	bufsA := a.bufs
	a.openProjectLocal(dirB)
	a.openProjectLocal(dirA)
	if got := filepath.Clean(a.projectName.Peek()); got != filepath.Clean(dirA) {
		t.Fatalf("active root = %q, want %q", got, dirA)
	}
	if a.bufs != bufsA {
		t.Fatal("reopen rebuilt the bundle instead of activating it")
	}
	if len(a.bundles) != 2 {
		t.Fatalf("bundles = %d, want 2", len(a.bundles))
	}
	if len(a.settings.OpenProjects) != 2 ||
		a.settings.OpenProjects[0].Path != dirA || a.settings.OpenProjects[1].Path != dirB {
		t.Fatalf("OpenProjects order = %+v, want [alpha beta]", a.settings.OpenProjects)
	}
	if a.settings.ActiveProject != localSessionKey(dirA) {
		t.Fatalf("ActiveProject = %q, want %q", a.settings.ActiveProject, localSessionKey(dirA))
	}
}

// 3a. LRU: a fifth clean project evicts the least recently used.
func TestBundleLRUEvictsOldestClean(t *testing.T) {
	a, _ := newBundleTesterApp(t, 1200)
	dirs := make([]string, 5)
	for i := range dirs {
		dirs[i] = bundleProjDir(t, string(rune('a'+i)), map[string]string{"f.txt": "x\n"})
		openBundleDir(t, a, dirs[i])
	}
	if len(a.bundles) != 4 {
		t.Fatalf("bundles = %d, want 4 after eviction", len(a.bundles))
	}
	if a.bundleByKey(localSessionKey(dirs[0])) != nil {
		t.Fatal("oldest bundle was not evicted")
	}
	if a.projectName.Peek() != filepath.Clean(dirs[4]) {
		t.Fatalf("active root = %q, want fifth project", a.projectName.Peek())
	}
}

// 3b. All-dirty LRU: refusing the eviction confirm keeps the bundle
// (cap temporarily exceeded); accepting destroys it.
func TestBundleLRUDirtySettleRejectAndAccept(t *testing.T) {
	setup := func(t *testing.T, allow bool) (*App, *projectBundle) {
		t.Helper()
		a, _ := newBundleTesterApp(t, 1200)
		var first *projectBundle
		for i := range 4 {
			dir := bundleProjDir(t, string(rune('a'+i)), map[string]string{"f.txt": "x\n"})
			b := openBundleDir(t, a, dir)
			if i == 0 {
				first = b
			}
			d := a.openRel("f.txt", nil, false)
			if d == nil {
				t.Fatalf("f.txt did not open in %s", dir)
			}
			d.Buffer.Set("dirty\n")
		}
		a.confirmDialog = func(string, string) bool { return allow }
		openBundleDir(t, a, bundleProjDir(t, "e", map[string]string{"f.txt": "x\n"}))
		return a, first
	}

	a, first := setup(t, false)
	if len(a.bundles) != 5 {
		t.Fatalf("rejected eviction: bundles = %d, want 5 retained", len(a.bundles))
	}
	if first.destroyed || a.bundleByKey(first.key) != first {
		t.Fatal("dirty LRU bundle destroyed despite refusal")
	}

	a2, first2 := setup(t, true)
	if len(a2.bundles) != 4 {
		t.Fatalf("accepted eviction: bundles = %d, want 4", len(a2.bundles))
	}
	if !first2.destroyed {
		t.Fatal("dirty LRU bundle not destroyed after acceptance")
	}
}

// 4. Close semantics: non-active close drops the bundle; closing
// the active hands over to the MRU; closing the last resets to the
// welcome page. A stub MRU cold-builds on handoff.
func TestBundleCloseNonActiveActiveAndLast(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	dirC := bundleProjDir(t, "gamma", map[string]string{"c.txt": "c\n"})
	bA := openBundleDir(t, a, dirA)
	bB := openBundleDir(t, a, dirB)
	bC := openBundleDir(t, a, dirC)

	a.closeBundle(bB)
	if !bB.destroyed || a.bundleByKey(bB.key) != nil {
		t.Fatal("non-active close did not destroy beta")
	}
	if a.activeBundle != bC {
		t.Fatal("closing inactive bundle disturbed the active one")
	}

	a.closeBundle(bC)
	if a.activeBundle != bA {
		t.Fatal("closing active did not hand over to MRU (alpha)")
	}
	if !bC.destroyed {
		t.Fatal("closed active bundle not destroyed")
	}

	a.closeBundle(bA)
	if a.hasProject.Peek() {
		t.Fatal("hasProject still true after closing the last bundle")
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("No project open.") {
		t.Fatalf("welcome text missing; texts=%q", tt.Texts())
	}
}

func TestBundleCloseActiveColdBuildsStubMRU(t *testing.T) {
	a, _ := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	a.settings.OpenProjects = []RecentProject{
		{Kind: "local", Path: dirA},
		{Kind: "local", Path: dirB},
	}
	a.seedStubsDone = false // the tester's first View already ran startup seeding (empty then)
	a.seedStubsFromSettings()
	if len(a.bundles) != 2 {
		t.Fatalf("stubs = %d, want 2", len(a.bundles))
	}
	stubB := a.bundles[1]
	a.activateBundle(a.bundles[0])
	if a.activeBundle == nil || a.activeBundle.desc.Path != dirA {
		t.Fatal("stub alpha did not cold-activate")
	}
	activeA := a.activeBundle
	a.closeBundle(activeA)
	if a.activeBundle != stubB {
		t.Fatal("handoff did not activate the stub MRU object")
	}
	if !stubB.built || stubB.bufs == nil {
		t.Fatal("stub MRU was not cold-built on handoff")
	}
	if a.projectName.Peek() != filepath.Clean(dirB) {
		t.Fatalf("active root = %q, want beta", a.projectName.Peek())
	}
}

// 5a. SSH bundle parked behind a local project reactivates with no
// re-dial; a disconnected SSH bundle stays disconnected.
func TestBundleRemoteParkNoRedial(t *testing.T) {
	a, dir := newRemoteTestApp(t)
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(100 * time.Millisecond)
	a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir}, "rumian")
	waitRemoteState(t, tt, a, remoteStateConnected)
	remoteB := a.activeBundle
	if remoteB == nil {
		t.Fatal("no active bundle after SSH connect")
	}
	a.openRel("a.txt", nil, false)

	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other)
	if dials.Load() != 1 {
		t.Fatalf("dials = %d, want 1", dials.Load())
	}
	a.activateBundle(remoteB)
	if dials.Load() != 1 {
		t.Fatalf("reactivation re-dialed: dials = %d, want 1", dials.Load())
	}
	if a.remoteHost.Peek() != "wuren@rumian" || a.remoteState.Peek() != remoteStateConnected {
		t.Fatalf("remote snapshot lost: host=%q state=%q", a.remoteHost.Peek(), a.remoteState.Peek())
	}
	if a.bufs != remoteB.bufs {
		t.Fatal("remote bufs object replaced on reactivation")
	}

	// Disconnect parks disconnected.
	a.remoteDisconnect()
	a.openProjectLocal(other)
	a.activateBundle(remoteB)
	if a.remoteState.Peek() != remoteStateDisconnected || !a.remoteBannerVisible() {
		t.Fatalf("disconnected state lost across park: %q", a.remoteState.Peek())
	}
}

// 5b. switchRemoteFolder acceptance destroys the old root's bundle;
// refusal leaves it untouched.
func TestBundleSwitchRemoteFolderDestroyAndRefuse(t *testing.T) {
	connect := func(t *testing.T) (*App, *ui.Tester, *atomic.Int32, string) {
		t.Helper()
		a, dir1 := newRemoteTestApp(t)
		dir2 := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir2, "b.txt"), []byte("b"), 0o644); err != nil {
			t.Fatal(err)
		}
		var dials atomic.Int32
		a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
			dials.Add(1)
			return transport.NewLocal(cfg.Root)
		}
		tt := ui.NewTester(a.View, 1200, 800)
		tt.Advance(100 * time.Millisecond)
		a.dialPanelSSH(transport.SSHConfig{Host: "rumian", User: "wuren", Root: dir1}, "rumian")
		waitRemoteState(t, tt, a, remoteStateConnected)
		return a, tt, &dials, dir2
	}

	// Accept (clean docs settle silently): old bundle destroyed.
	a, tt, _, dir2 := connect(t)
	oldB := a.activeBundle
	a.openRel("a.txt", nil, false)
	a.switchRemoteFolder(dir2)
	if !pollUntil(tt, func() bool { return a.projectName.Peek() == filepath.Clean(dir2) }) {
		t.Fatalf("switch never landed: project=%q texts=%q", a.projectName.Peek(), tt.Texts())
	}
	if !oldB.destroyed {
		t.Fatal("old root bundle survived an accepted folder switch")
	}
	if a.bundleByKey(oldB.key) != nil {
		t.Fatal("old root still resolvable after switch")
	}
	if len(a.bundles) != 1 {
		t.Fatalf("bundles = %d, want 1 (new root only)", len(a.bundles))
	}

	// Refuse (dirty doc, confirm=false): old bundle untouched.
	a2, tt2, dials2, dir2b := connect(t)
	oldB2 := a2.activeBundle
	projBefore := a2.projectName.Peek()
	d := a2.openRel("a.txt", nil, false)
	d.Buffer.Set("dirty")
	a2.confirmDialog = func(string, string) bool { return false }
	a2.switchRemoteFolder(dir2b)
	if !pollUntil(tt2, func() bool { return dials2.Load() >= 2 }) {
		t.Fatal("second dial never happened")
	}
	settle(t, tt2)
	if a2.activeBundle != oldB2 || oldB2.destroyed {
		t.Fatal("refused switch disturbed the old bundle")
	}
	if a2.projectName.Peek() != projBefore {
		t.Fatalf("project changed despite refusal: %q -> %q", projBefore, a2.projectName.Peek())
	}
	if len(a2.bundles) != 1 {
		t.Fatalf("bundles = %d, want 1 after refusal", len(a2.bundles))
	}
}

// 6a. Wide capsules: both names present, click switches, the
// right-click menu closes a non-active project.
func TestBundleCapsulesWide(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("capsule click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if !strings.HasSuffix(filepath.Clean(a.projectName.Peek()), "alpha") {
		t.Fatalf("capsule click did not switch: %q", a.projectName.Peek())
	}
	if err := tt.Click("beta"); err != nil {
		t.Fatalf("capsule click back: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)

	if err := tt.RightClick("alpha"); err != nil {
		t.Fatalf("capsule right-click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	found := false
	for _, m := range tt.Menu() {
		if m == "Close Project" {
			found = true
		}
	}
	if !found {
		t.Fatalf("capsule menu = %v, want Close Project", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Close Project"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if len(a.bundles) != 1 || strings.HasSuffix(filepath.Clean(a.bundles[0].name), "alpha") {
		t.Fatalf("menu close left bundles=%d", len(a.bundles))
	}
}

// 6b. Narrow fold: "[2 ▾]" opens the list; the list activates and
// closes projects.
func TestBundleFoldCapsuleNarrow(t *testing.T) {
	a, tt := newBundleTesterApp(t, 800)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("2 ▾") {
		t.Fatalf("fold capsule missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("2 ▾"); err != nil {
		t.Fatalf("fold capsule click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if !a.projectsOpen.Peek() {
		t.Fatal("projects panel did not open")
	}
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("panel activate: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if !strings.HasSuffix(filepath.Clean(a.projectName.Peek()), "alpha") {
		t.Fatalf("panel activation failed: %q", a.projectName.Peek())
	}
	if err := tt.Click("2 ▾"); err != nil {
		t.Fatalf("fold capsule reopen: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("Close beta"); err != nil {
		t.Fatalf("panel close: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if len(a.bundles) != 1 {
		t.Fatalf("bundles = %d, want 1 after panel close", len(a.bundles))
	}
	if a.projectsOpen.Peek() {
		t.Fatal("panel stayed open after dropping below 2 projects")
	}
}

// 6c. Ctrl+Alt+1 activates the first bundle; the single-project
// title bar keeps its classic buttons.
func TestBundleShortcutAndSingleTitleBar(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	openBundleDir(t, a, dirA)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Open Folder…") {
		t.Fatalf("single-project Open Folder missing; texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("Connect SSH…"); !ok {
		t.Fatalf("single-project Connect SSH missing; texts=%q", tt.Texts())
	}
	openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Ctrl|ui.Alt, ui.Key1)
	tt.Advance(100 * time.Millisecond)
	if got := filepath.Clean(a.projectName.Peek()); got != filepath.Clean(dirA) {
		t.Fatalf("Ctrl+Alt+1 root = %q, want alpha", got)
	}
}

// 7a. Persistence round trip: settings carry OpenProjects +
// ActiveProject; a fresh App cold-activates only the active one,
// the rest stay unbuilt stubs.
func TestBundlePersistenceRoundTrip(t *testing.T) {
	settingsDir := t.TempDir()
	settingsPath := filepath.Join(settingsDir, "settings.json")
	t.Setenv("VSGO_SETTINGS", settingsPath)

	a1 := New()
	closeAppOnCleanup(t, a1)
	tt1 := ui.NewTester(a1.View, 1200, 800)
	tt1.Advance(100 * time.Millisecond)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	openBundleDir(t, a1, dirA)
	openBundleDir(t, a1, dirB)
	if len(a1.settings.OpenProjects) != 2 || a1.settings.ActiveProject != localSessionKey(dirB) {
		t.Fatalf("persisted in-memory list wrong: %+v active=%q",
			a1.settings.OpenProjects, a1.settings.ActiveProject)
	}
	raw, err := os.ReadFile(statePathFor(settingsPath))
	if err != nil {
		t.Fatalf("state file: %v", err)
	}
	var stateObj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stateObj); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"openProjects", "activeProject"} {
		if _, ok := stateObj[k]; !ok {
			t.Fatalf("state.json missing %q (has %v)", k, stateObj)
		}
	}
	if !strings.Contains(string(stateObj["openProjects"]), "alpha") {
		t.Fatalf("openProjects = %s, want alpha inside", stateObj["openProjects"])
	}

	a2 := New()
	closeAppOnCleanup(t, a2)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(200 * time.Millisecond)
	if a2.activeBundle == nil || a2.activeBundle.desc.Path != dirB {
		t.Fatalf("fresh app active = %+v, want beta cold-activated", a2.activeBundle)
	}
	if len(a2.bundles) != 2 {
		t.Fatalf("fresh bundles = %d, want 2 stubs+active", len(a2.bundles))
	}
	stub := a2.bundles[0]
	if stub.desc.Path != dirA || stub.built || stub.bufs != nil || stub.lspm != nil {
		t.Fatalf("non-active bundle was built at startup: %+v", stub)
	}
}

// 7b. Merge layer: both-changed openProjects union by key with the
// latest writer's order first; activeProject splices.
func TestMergeOpenProjectsUnion(t *testing.T) {
	mk := func(list []RecentProject, active string) map[string]json.RawMessage {
		_, state := partitionSettingsMaps(Settings{OpenProjects: list, ActiveProject: active})
		return state
	}
	rp := func(p string) RecentProject { return RecentProject{Kind: "local", Path: p} }
	snap := mk([]RecentProject{rp("/a")}, "local|/a")
	disk := mk([]RecentProject{rp("/a"), rp("/b")}, "local|/a")
	cur := mk([]RecentProject{rp("/a"), rp("/c")}, "local|/c")
	prefs := map[string]json.RawMessage{"schemaVersion": json.RawMessage("3")}
	_, state, err := mergeSettingsPartitions(prefs, disk, prefs, cur, prefs, snap)
	if err != nil {
		t.Fatal(err)
	}
	var merged []RecentProject
	if err := json.Unmarshal(state["openProjects"], &merged); err != nil {
		t.Fatal(err)
	}
	if len(merged) != 3 || merged[0].Path != "/a" || merged[1].Path != "/c" || merged[2].Path != "/b" {
		t.Fatalf("merged order = %+v, want [/a /c /b]", merged)
	}
	var active string
	if err := json.Unmarshal(state["activeProject"], &active); err != nil {
		t.Fatal(err)
	}
	if active != "local|/c" {
		t.Fatalf("activeProject = %q, want latest writer local|/c", active)
	}
}
