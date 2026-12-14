package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	isettings "vsgo/internal/settings"
)

func TestProjectRegistryUnionDedupCleanup(t *testing.T) {
	h := &runtimeHub{projects: map[string]sharedProject{}}
	a := []sharedProject{
		{Key: "k1", Name: "alpha", OwnerSlot: "main", Trusted: true},
		{Key: "k2", Name: "beta", OwnerSlot: "main"},
	}
	if !h.setWindowProjects("main", a) {
		t.Fatal("first set reported no change")
	}
	if h.setWindowProjects("main", a) {
		t.Fatal("identical set reported a change")
	}
	b := []sharedProject{
		{Key: "k2", Name: "beta-copy", OwnerSlot: "main-2"},
		{Key: "k3", Name: "gamma", OwnerSlot: "main-2", Remote: true},
	}
	h.setWindowProjects("main-2", b)
	all := h.allProjects()
	if len(all) != 3 {
		t.Fatalf("union = %+v, want 3 entries", all)
	}
	for _, p := range all {
		if p.Key == "k2" && p.OwnerSlot != "main" {
			t.Fatalf("duplicate key owner = %q, want first owner main", p.OwnerSlot)
		}
	}
	if all[0].Name != "alpha" || all[1].Name != "beta" || all[2].Name != "gamma" {
		t.Fatalf("allProjects order = %+v, want name order alpha/beta/gamma", all)
	}
	h.setWindowProjects("main-2", nil)
	if got := h.allProjects(); len(got) != 2 {
		t.Fatalf("after owner cleanup = %+v, want 2", got)
	}
	h.clearWindowProjects("main")
	if got := h.allProjects(); len(got) != 0 {
		t.Fatalf("after clear = %+v, want empty", got)
	}
}

func TestProjectRegistryNilHubSafe(t *testing.T) {
	var h *runtimeHub
	if h.setWindowProjects("main", []sharedProject{{Key: "k"}}) {
		t.Fatal("nil hub set reported change")
	}
	if h.clearWindowProjects("main") {
		t.Fatal("nil hub clear reported change")
	}
	if got := h.allProjects(); len(got) != 0 {
		t.Fatalf("nil hub projects = %+v", got)
	}
	(&App{}).syncProjectRegistry()
	(&App{}).clearProjectRegistry()
	if got := (&App{}).sharedProjectCapsules(); len(got) != 0 {
		t.Fatalf("bare app capsules = %+v", got)
	}
}

func newSharedProjectApps(t *testing.T, width int) (*runtimeHub, *App, *App, *ui.Tester, *ui.Tester) {
	t.Helper()
	p := tempSettingsFile(t)
	hub := NewRuntimeHub(p)
	a := NewWithHub(hub)
	closeAppOnCleanup(t, a)
	b := NewWithHub(hub)
	closeAppOnCleanup(t, b)
	o := newWindowOrchestratorWithHub(hub)
	o.ensureRegistered(a)
	o.ensureRegistered(b)
	ttA := ui.NewTester(a.View, float32(width), 800)
	ttA.Advance(150 * time.Millisecond)
	ttB := ui.NewTester(b.View, float32(width), 800)
	ttB.Advance(150 * time.Millisecond)
	return hub, a, b, ttA, ttB
}

func TestSharedProjectCapsulesBothWindows(t *testing.T) {
	_, a, b, ttA, ttB := newSharedProjectApps(t, 1280)
	if !s1HasExact(ttB, "Open Folder…") {
		t.Fatalf("globally empty title bar lacks Open Folder…; texts=%q", ttB.Texts())
	}
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if b.activeBundle != nil {
		t.Fatalf("b active = %v, want nil (foreign only)", b.activeBundle)
	}
	if !s1HasExact(ttB, "alpha") {
		t.Fatalf("b lacks foreign alpha capsule; texts=%q", ttB.Texts())
	}
	capsule, _ := ttB.Find("Add Project")
	for _, gone := range []string{"Open Folder…", "Connect SSH…"} {
		if r, ok := ttB.Find(gone); ok && r.Y >= capsule.Y-4 && r.Y <= capsule.Y+40 {
			t.Fatalf("%q still in b title bar with foreign project; rect=%v", gone, r)
		}
	}
	openBundleDir(t, b, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if !s1HasExact(ttA, "alpha") || !s1HasExact(ttA, "beta") {
		t.Fatalf("a lacks merged capsules; texts=%q", ttA.Texts())
	}
	if !s1HasExact(ttB, "alpha") || !s1HasExact(ttB, "beta") {
		t.Fatalf("b lacks merged capsules; texts=%q", ttB.Texts())
	}
	if len(a.sharedProjectCapsules()) != 2 || len(b.sharedProjectCapsules()) != 2 {
		t.Fatalf("merged views a=%d b=%d, want 2/2", len(a.sharedProjectCapsules()), len(b.sharedProjectCapsules()))
	}
	for _, v := range a.sharedProjectCapsules() {
		if v.bundle != nil && v.foreign != nil {
			t.Fatalf("capsule view has both local and foreign: %+v", v)
		}
	}
	if u := ttA.Untracked(); len(u) > 0 {
		t.Errorf("a untracked reads: %v", u)
	}
	if u := ttB.Untracked(); len(u) > 0 {
		t.Errorf("b untracked reads: %v", u)
	}
}

func TestSharedProjectCapsuleClickFocusesOwner(t *testing.T) {
	_, a, b, ttA, ttB := newSharedProjectApps(t, 1280)
	bA := openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	bB := openBundleDir(t, b, bundleProjDir(t, "delta", map[string]string{"d.txt": "d\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if err := ttB.Click("alpha"); err != nil {
		t.Fatalf("foreign capsule click: %v; texts=%q", err, ttB.Texts())
	}
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if a.activeBundle != bA {
		t.Fatalf("owner active bundle changed: %v", a.activeBundle)
	}
	if b.activeBundle != bB {
		t.Fatal("click changed b active bundle; foreign capsule must not activate locally")
	}
}

// A pinned project stays on the row after it closes; clicking its chip
// in another window opens it there.
func TestSharedShortcutOpensClosedProject(t *testing.T) {
	hub, a, b, ttA, ttB := newSharedProjectApps(t, 1280)
	bA := openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	a.closeBundle(bA)
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if a.activeBundle != nil {
		t.Fatal("precondition: a still holds the project")
	}
	if !s1HasExact(ttB, "alpha") {
		t.Fatalf("shortcut chip missing in b; texts=%q", ttB.Texts())
	}
	if err := ttB.Click("alpha"); err != nil {
		t.Fatalf("chip click: %v; texts=%q", err, ttB.Texts())
	}
	ttB.Advance(300 * time.Millisecond)
	if b.activeBundle == nil || bundleDisplayName(b.activeBundle) != "alpha" {
		t.Fatalf("b did not open the pinned project: %+v", b.activeBundle)
	}
	if owner, ok := hub.projectOwnerSlot(bA.key); !ok || owner != b.slotID() {
		t.Fatalf("project owner = %q (ok=%v), want b slot %q", owner, ok, b.slotID())
	}
}

func TestSharedProjectCapsulesNarrowFoldAndPanel(t *testing.T) {
	_, a, b, ttA, ttB := newSharedProjectApps(t, 800)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if !s1HasExact(ttB, "alpha") || s1HasExact(ttB, "1 ▾") {
		t.Fatalf("single foreign fold should show its name; texts=%q", ttB.Texts())
	}
	openBundleDir(t, b, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	ttA.Advance(150 * time.Millisecond)
	ttB.Advance(150 * time.Millisecond)
	if !s1HasExact(ttA, "2 ▾") || !s1HasExact(ttB, "2 ▾") {
		t.Fatalf("two-project fold should show count; a=%q b=%q", ttA.Texts(), ttB.Texts())
	}
	if err := ttA.Click("2 ▾"); err != nil {
		t.Fatalf("fold click: %v; texts=%q", err, ttA.Texts())
	}
	ttA.Advance(150 * time.Millisecond)
	if !a.projectsOpen.Peek() {
		t.Fatal("fold capsule did not open projects panel")
	}
	if !ttA.HasText("beta") || !ttA.HasText("In another window") {
		t.Fatalf("panel lacks foreign row/status; texts=%q", ttA.Texts())
	}
	if r, ok := ttA.Find("×"); ok {
		t.Fatalf("panel shows a close button (rect=%v); foreign rows must not offer Close", r)
	}

	if u := ttA.Untracked(); len(u) > 0 {
		t.Errorf("a untracked reads: %v", u)
	}
}

func shortcutTestDesc(name string) RecentProject {
	return RecentProject{Kind: "local", Path: filepath.Join("root", name)}
}

func shortcutNames(list []RecentProject) []string {
	names := make([]string, 0, len(list))
	for _, r := range list {
		names = append(names, recentProjectName(r))
	}
	return names
}

func TestPinProjectShortcutKeepsIndex(t *testing.T) {
	p := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.ProjectShortcuts = []RecentProject{
		shortcutTestDesc("alpha"), shortcutTestDesc("beta"), shortcutTestDesc("gamma"),
	}
	updated := shortcutTestDesc("beta")
	updated.LastOpened = 42
	a.pinProjectShortcut(updated)
	if got, want := shortcutNames(a.settings.ProjectShortcuts), []string{"alpha", "beta", "gamma"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pinning existing shortcut reordered row: got %v, want %v", got, want)
	}
	if idx := a.projectShortcutIndex(sessionKeyForDesc(updated)); idx != 1 {
		t.Fatalf("beta index = %d, want 1", idx)
	}
	if got := a.settings.ProjectShortcuts[1].LastOpened; got != 42 {
		t.Fatalf("beta entry not updated in place: %+v", a.settings.ProjectShortcuts[1])
	}
	if got, want := shortcutNames(loadSettings(p).ProjectShortcuts), []string{"alpha", "beta", "gamma"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("persisted order = %v, want %v", got, want)
	}
}

func TestPinProjectShortcutNewAppendsAndCaps(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	for i := range isettings.MaxProjectShortcuts {
		a.pinProjectShortcut(shortcutTestDesc(fmt.Sprintf("p%02d", i)))
	}
	if len(a.settings.ProjectShortcuts) != isettings.MaxProjectShortcuts {
		t.Fatalf("row len = %d, want cap %d", len(a.settings.ProjectShortcuts), isettings.MaxProjectShortcuts)
	}
	if got := shortcutNames(a.settings.ProjectShortcuts); got[0] != "p00" || got[len(got)-1] != "p11" {
		t.Fatalf("initial shortcut order = %v, want p00…p11", got)
	}
	a.pinProjectShortcut(shortcutTestDesc("fresh"))
	if len(a.settings.ProjectShortcuts) != isettings.MaxProjectShortcuts {
		t.Fatalf("row len after new pin = %d, want cap %d", len(a.settings.ProjectShortcuts), isettings.MaxProjectShortcuts)
	}
	if got := recentProjectName(a.settings.ProjectShortcuts[len(a.settings.ProjectShortcuts)-1]); got != "fresh" {
		t.Fatalf("new shortcut not at end: %q", got)
	}
	if a.projectShortcutIndex(sessionKeyForDesc(shortcutTestDesc("p00"))) >= 0 {
		t.Fatal("oldest shortcut should have been capped out")
	}
}

func TestMoveProjectShortcutClampsAndPersists(t *testing.T) {
	p := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.ProjectShortcuts = []RecentProject{
		shortcutTestDesc("alpha"), shortcutTestDesc("beta"),
		shortcutTestDesc("gamma"), shortcutTestDesc("delta"),
	}
	if !a.moveProjectShortcut(0, 2) {
		t.Fatal("move(0, 2) reported no change")
	}
	if got, want := shortcutNames(a.settings.ProjectShortcuts), []string{"beta", "gamma", "alpha", "delta"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after move(0,2) = %v, want %v", got, want)
	}
	if !a.moveProjectShortcut(3, -5) {
		t.Fatal("move(3, -5) reported no change")
	}
	if got, want := shortcutNames(a.settings.ProjectShortcuts), []string{"delta", "beta", "gamma", "alpha"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after clamped move = %v, want %v", got, want)
	}
	if !a.moveProjectShortcut(0, 99) {
		t.Fatal("move(0, 99) should clamp to the end and move")
	}
	if got, want := shortcutNames(a.settings.ProjectShortcuts), []string{"beta", "gamma", "alpha", "delta"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after move(0,99) = %v, want %v", got, want)
	}
	for _, bad := range [][2]int{{-1, 0}, {99, 0}, {1, 1}} {
		if a.moveProjectShortcut(bad[0], bad[1]) {
			t.Fatalf("move(%d, %d) reported a change", bad[0], bad[1])
		}
	}
	if got, want := shortcutNames(loadSettings(p).ProjectShortcuts), []string{"beta", "gamma", "alpha", "delta"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("persisted order = %v, want %v", got, want)
	}
}

func TestProjectChipDragReordersRow(t *testing.T) {
	a, ttA := newBundleTesterApp(t, 1280)
	alpha := openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	gamma := openBundleDir(t, a, bundleProjDir(t, "gamma", map[string]string{"g.txt": "g\n"}))
	ttA.Advance(150 * time.Millisecond)
	if got, want := shortcutNames(a.settings.ProjectShortcuts), []string{"alpha", "beta", "gamma"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("precondition shortcuts = %v, want %v", got, want)
	}
	alphaRect, ok := ttA.Find("alpha")
	if !ok {
		t.Fatalf("alpha chip missing; texts=%q", ttA.Texts())
	}
	gammaRect, ok := ttA.Find("gamma")
	if !ok {
		t.Fatalf("gamma chip missing; texts=%q", ttA.Texts())
	}
	from := ui.Point{X: alphaRect.X + alphaRect.W/2, Y: alphaRect.Y + alphaRect.H/2}
	to := ui.Point{X: gammaRect.X + 2, Y: gammaRect.Y + gammaRect.H/2}
	ttA.Drag(from, to)
	ttA.Advance(150 * time.Millisecond)
	if got, want := shortcutNames(a.settings.ProjectShortcuts), []string{"beta", "alpha", "gamma"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("shortcuts after chip drag = %v, want %v", got, want)
	}
	if a.capsuleDrag != nil && a.capsuleDrag.Active {
		t.Fatal("chip drag still active after release")
	}
	if a.activeBundle != gamma {
		t.Fatalf("chip drag leaked a click: active = %v, want gamma bundle", a.activeBundle)
	}
	_ = alpha
	if u := ttA.Untracked(); len(u) > 0 {
		t.Errorf("a untracked reads: %v", u)
	}
}
