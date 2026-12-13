package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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
