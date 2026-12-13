package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The right-side action group folds below the shared 900px narrow
// threshold and is present from there up (T-0046).
func TestTitleActionsVisibleBand(t *testing.T) {
	for width, want := range map[int]bool{
		0: false, 899: false, 900: true, 959: true, 1400: true,
	} {
		if got := titleActionsVisible(width); got != want {
			t.Errorf("titleActionsVisible(%d) = %v, want %v", width, got, want)
		}
	}
}

// The title bar's right-side buttons exist at a wide-enough window
// and New Window/Commands reach their existing entry points:
// Commands opens the command palette. Settings and the theme
// toggle live in the activity rail's bottom group, not the title
// bar; the rail Settings button opens the settings panel and
// the rail theme toggle cycles the theme mode. The centered
// title and the left pill buttons keep rendering alongside them.
func TestTitleBarRightButtonsClickThrough(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	if a.themeMode.Peek() != "" {
		t.Skip("VSGO_THEME set in environment")
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)

	for _, want := range []string{"Open Folder…", "Connect SSH…", "New Window", "Commands"} {
		if !tt.HasText(want) {
			t.Errorf("title bar missing %q; texts=%q", want, tt.Texts())
		}
	}
	// Settings lives in the rail now: its rect sits in the left
	// rail below the title bar, next to (above) the theme toggle,
	// and no exact "Theme" title button remains.
	setRect, ok := tt.Find("Settings")
	if !ok {
		t.Fatalf("rail Settings button missing; texts=%q", tt.Texts())
	}
	if setRect.X > 80 || setRect.Y < 100 {
		t.Fatalf("Settings not in the activity rail; rect=%v texts=%q", setRect, tt.Texts())
	}
	for _, got := range tt.Texts() {
		if got == "Theme" {
			t.Fatalf("title-bar Theme button still present; texts=%q", tt.Texts())
		}
	}
	// The centered title carries the focused document only: the project
	// name already lives in the capsule row and must not repeat here.
	a.projectName.Set(filepath.Join("work", "myproj"))
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("myproj - vsgo") {
		t.Fatalf("centered title duplicated the project name; texts=%q", tt.Texts())
	}

	if err := tt.Click("Commands"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("Commands button did not open the picker")
	}
	a.closePicker()
	tt.Advance(100 * time.Millisecond)

	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !a.settingsOpen.Peek() {
		t.Fatal("Settings button did not open settings")
	}
	a.closeSettings()
	tt.Advance(100 * time.Millisecond)

	before := a.themeMode.Peek()
	if err := tt.Click("Toggle Theme"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.themeMode.Peek(); got == before {
		t.Fatalf("rail theme toggle did not cycle themeMode (still %q)", got)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// Below the narrow threshold the title bar's right-side group
// (New Window/Commands) is gone while the left actions and the
// shell keep rendering; the rail's Settings button is not part
// of that group and stays. Exact-text matching: the welcome
// hint line contains the word "Settings" as a substring, which
// HasText would mistake for a button.
func TestTitleBarRightButtonsFoldNarrow(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 800, 700)
	tt.Advance(100 * time.Millisecond)
	hasExact := func(want string) bool {
		for _, got := range tt.Texts() {
			if got == want {
				return true
			}
		}
		return false
	}
	for _, gone := range []string{"Commands", "Theme"} {
		if hasExact(gone) {
			t.Fatalf("right-side action %q should fold at 800px; texts=%q", gone, tt.Texts())
		}
	}
	if r, ok := tt.Find("Settings"); !ok || r.X > 80 || r.Y < 100 {
		t.Fatalf("rail Settings missing at narrow width; rect=%v ok=%v texts=%q", r, ok, tt.Texts())
	}
	if !tt.HasText("Open Folder…") {
		t.Fatalf("left actions missing at narrow width; texts=%q", tt.Texts())
	}
}

// T-0068: the logo cell spans the activity card's column, so
// the logo centers on the activity buttons' center x; a large
// left inset (macOS traffic lights) clamps the cell to the
// logo's content width instead of overlapping the controls.
func TestLogoCellWidth(t *testing.T) {
	for _, tc := range []struct {
		inset, content, want float32
	}{
		{8, 18, 48},   // Windows/Linux: the card's full 48px span
		{8, 36, 48},   // text fallback at the common inset
		{20, 18, 36},  // narrower span, still above content
		{38, 18, 18},  // span below content: clamp to content
		{84, 18, 18},  // macOS traffic-light inset: clamp
		{84, 36, 36},  // macOS traffic-light inset, text logo
		{200, 18, 18}, // extreme inset never goes negative
	} {
		if got := logoCellWidth(tc.inset, tc.content); got != tc.want {
			t.Errorf("logoCellWidth(%v, %v) = %v, want %v", tc.inset, tc.content, got, tc.want)
		}
	}
}

// T-0068: at a normal window the title-bar logo's center x
// matches the activity bar's Explorer button center x.
func TestTitleBarLogoCentersOnActivityColumn(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	logo, ok := tt.Find("vsgo")
	if !ok {
		t.Fatalf("title-bar logo not found; texts=%q", tt.Texts())
	}
	explorer, ok := tt.Find("Explorer")
	if !ok {
		t.Fatalf("Explorer button not found; texts=%q", tt.Texts())
	}
	lc := float64(logo.X) + float64(logo.W)/2
	ec := float64(explorer.X) + float64(explorer.W)/2
	if diff := lc - ec; diff < -1 || diff > 1 {
		t.Fatalf("logo center %.1f != activity center %.1f (diff %.1f); logo=%+v explorer=%+v",
			lc, ec, diff, logo, explorer)
	}
}

// T-0068: while a remote session is active the Open Local icon
// button stays present and clickable below the 900px fold
// threshold (it is exempt from titleActionsVisible — the only
// visible way back to the local host), while the title bar's
// Commands still folds away. Settings lives in the rail and
// stays at any width.
func TestTitleBarOpenLocalVisibleNarrowRemote(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 800, 700)
	tt.Advance(100 * time.Millisecond)
	a.remoteHost.Set("rumian")
	tt.Advance(100 * time.Millisecond)
	r, ok := tt.Find("Open Local Folder…")
	if !ok {
		t.Fatalf("Open Local button missing at 800px in a remote session; texts=%q", tt.Texts())
	}
	if r.X < 0 || r.Y < 0 || float64(r.X)+float64(r.W) > 800 {
		t.Fatalf("Open Local button rect %v escapes the 800px window", r)
	}
	for _, gone := range []string{"Commands", "Theme"} {
		for _, got := range tt.Texts() {
			if got == gone {
				t.Fatalf("%q should still fold at 800px even in a remote session; texts=%q", gone, tt.Texts())
			}
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// One project must still show its capsule (and hide the Open/Connect
// pair) at wide width; opening a second keeps both capsules.
func TestTitleBarSingleProjectCapsuleWide(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1280)
	if !s1HasExact(tt, "Open Folder…") {
		t.Fatalf("no-project title bar lacks Open Folder…; texts=%q", tt.Texts())
	}
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	tt.Advance(150 * time.Millisecond)
	if !s1HasExact(tt, "alpha") {
		t.Fatalf("single-project capsule missing at 1280px; texts=%q", tt.Texts())
	}
	// The welcome page also offers Open/Connect, so scope the gone
	// check to the title-bar band (the capsule row's y neighborhood).
	capsule, _ := tt.Find("Add Project")
	for _, gone := range []string{"Open Folder…", "Connect SSH…"} {
		if r, ok := tt.Find(gone); ok && r.Y >= capsule.Y-4 && r.Y <= capsule.Y+40 {
			t.Fatalf("%q still shown in title bar with one project; rect=%v texts=%q", gone, r, tt.Texts())
		}
	}
	if !tt.HasText("Add Project") {
		t.Fatalf("single-project capsule row lacks Add Project; texts=%q", tt.Texts())
	}
	if tt.HasText("alpha - vsgo") {
		t.Fatalf("centered title duplicated the project name; texts=%q", tt.Texts())
	}
	if r, ok := tt.Find("alpha"); !ok || r.X < 0 || float64(r.X)+float64(r.W) > 1280 {
		t.Fatalf("alpha capsule rect %v ok=%v escapes 1280px", r, ok)
	}
	openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	tt.Advance(150 * time.Millisecond)
	// One project per window: beta replaced alpha, but alpha's shortcut
	// chip stays pinned (newest first) for reopening.
	if !s1HasExact(tt, "alpha") || !s1HasExact(tt, "beta") {
		t.Fatalf("shortcut chips missing; texts=%q", tt.Texts())
	}
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("chip click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)
	if a.activeBundle == nil || bundleDisplayName(a.activeBundle) != "alpha" {
		t.Fatalf("chip click did not switch back to alpha: %+v", a.activeBundle)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// The centered title is the focused document's name only; the project
// name lives in the capsule row.
func TestTitleBarCenteredTitleShowsDocOnly(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1280)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("a.txt"); err != nil {
		t.Fatalf("open a.txt: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("a.txt - vsgo") {
		t.Fatalf("centered title lacks the document name; texts=%q", tt.Texts())
	}
	if tt.HasText("alpha - vsgo") {
		t.Fatalf("centered title still repeats the project name; texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}

// At narrow width one project folds to its name (not "1 ▾") and the
// fold still opens the projects panel.
func TestTitleBarSingleProjectCapsuleNarrow(t *testing.T) {
	a, tt := newBundleTesterApp(t, 800)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	tt.Advance(150 * time.Millisecond)
	if !s1HasExact(tt, "alpha") {
		t.Fatalf("single-project fold capsule missing at 800px; texts=%q", tt.Texts())
	}
	if s1HasExact(tt, "1 ▾") {
		t.Fatalf("single project still folds to count; texts=%q", tt.Texts())
	}
	if r, ok := tt.Find("alpha"); !ok || r.X < 0 || float64(r.X)+float64(r.W) > 800 {
		t.Fatalf("alpha fold rect %v ok=%v escapes 800px", r, ok)
	}
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("fold capsule click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if !a.projectsOpen.Peek() {
		t.Fatal("single-project fold capsule did not open the projects panel")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}
