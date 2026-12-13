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

// 2. Cold dedup: reopening the live bundle's root activates it
// instead of rebuilding; a different root retires the old bundle.
func TestBundleColdDedupActivatesExisting(t *testing.T) {
	a, _ := newBundleTesterApp(t, 1200)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	dirB := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(dirA)
	bufsA := a.bufs
	a.openProjectLocal(dirB)
	a.openProjectLocal(dirB)
	if got := filepath.Clean(a.projectName.Peek()); got != filepath.Clean(dirB) {
		t.Fatalf("active root = %q, want %q", got, dirB)
	}
	if a.bufs == bufsA {
		t.Fatal("second project reused the retired bundle")
	}
	if len(a.bundles) != 1 {
		t.Fatalf("bundles = %d, want 1 (one project per window)", len(a.bundles))
	}
	if len(a.settings.OpenProjects) != 1 || a.settings.OpenProjects[0].Path != dirB {
		t.Fatalf("OpenProjects = %+v, want [beta]", a.settings.OpenProjects)
	}
	if a.settings.ActiveProject != localSessionKey(dirB) {
		t.Fatalf("ActiveProject = %q, want %q", a.settings.ActiveProject, localSessionKey(dirB))
	}
}

// 3. Replacing the project settles the outgoing one: a refused
// discard confirm keeps the window as it is, accepting replaces it.
func TestBundleReplaceSettleRejectAndAccept(t *testing.T) {
	setup := func(t *testing.T, allow bool) *App {
		t.Helper()
		a, _ := newBundleTesterApp(t, 1200)
		dir := bundleProjDir(t, "alpha", map[string]string{"f.txt": "x\n"})
		openBundleDir(t, a, dir)
		d := a.openRel("f.txt", nil, false)
		if d == nil {
			t.Fatal("f.txt did not open")
		}
		d.Buffer.Set("dirty\n")
		a.confirmDialog = func(string, string) bool { return allow }
		openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"f.txt": "x\n"}))
		return a
	}

	a := setup(t, false)
	if len(a.bundles) != 1 || filepath.Base(filepath.Clean(a.projectName.Peek())) != "alpha" {
		t.Fatalf("refused replace: bundles=%d project=%q", len(a.bundles), a.projectName.Peek())
	}
	if d, ok := a.bufs.Get("f.txt"); !ok || !d.Buffer.Modified() {
		t.Fatal("refused replace lost the dirty document")
	}

	a2 := setup(t, true)
	if len(a2.bundles) != 1 || filepath.Base(filepath.Clean(a2.projectName.Peek())) != "beta" {
		t.Fatalf("accepted replace: bundles=%d project=%q", len(a2.bundles), a2.projectName.Peek())
	}
}

// 4. Close semantics: closing the window's project resets to the
// welcome page; its shortcut chip stays for reopening.
func TestBundleCloseLastReturnsToWelcome(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1200)
	bA := openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	tt.Advance(100 * time.Millisecond)
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatalf("capsule right-click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.ChooseMenuItem("Close Project"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !bA.destroyed || a.bundleByKey(bA.key) != nil {
		t.Fatal("Close Project did not retire the bundle")
	}
	if a.hasProject.Peek() {
		t.Fatal("hasProject still true after closing the only project")
	}
	if !tt.HasText("No project open.") {
		t.Fatalf("welcome text missing; texts=%q", tt.Texts())
	}
	if !s1HasExact(tt, "alpha") {
		t.Fatalf("shortcut chip dropped with the project; texts=%q", tt.Texts())
	}
	// Clicking the chip reopens the project.
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("reopen chip click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if a.activeBundle == nil || bundleDisplayName(a.activeBundle) != "alpha" {
		t.Fatalf("chip click did not reopen the project: %+v", a.activeBundle)
	}
}

// 5. A remote project is retired like any other: switching to a local
// folder drops the SSH bundle instead of parking it.
func TestBundleRemoteRetiredOnLocalOpen(t *testing.T) {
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

	other := bundleProjDir(t, "localproj", map[string]string{"b.txt": "b\n"})
	a.openProjectLocal(other)
	if dials.Load() != 1 {
		t.Fatalf("dials = %d, want 1", dials.Load())
	}
	if !remoteB.destroyed {
		t.Fatal("remote bundle survived the local open")
	}
	if len(a.bundles) != 1 {
		t.Fatalf("bundles = %d, want 1", len(a.bundles))
	}
	if a.remoteHost.Peek() != "" {
		t.Fatalf("remote session marker left behind: %q", a.remoteHost.Peek())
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

// 7. Persistence round trip: settings carry the window's project and
// the active key; a fresh App reopens it.
func TestBundlePersistenceRoundTrip(t *testing.T) {
	settingsDir := t.TempDir()
	settingsPath := filepath.Join(settingsDir, "settings.json")
	t.Setenv("VSGO_SETTINGS", settingsPath)

	a1 := New()
	closeAppOnCleanup(t, a1)
	tt1 := ui.NewTester(a1.View, 1200, 800)
	tt1.Advance(100 * time.Millisecond)
	dirA := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	openBundleDir(t, a1, dirA)
	if len(a1.settings.OpenProjects) != 1 || a1.settings.ActiveProject != localSessionKey(dirA) {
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
	if a2.activeBundle == nil || a2.activeBundle.desc.Path != dirA {
		t.Fatalf("fresh app active = %+v, want alpha reopened", a2.activeBundle)
	}
	if len(a2.bundles) != 1 {
		t.Fatalf("fresh bundles = %d, want 1", len(a2.bundles))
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
