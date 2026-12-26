package app

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

func TestMotionContextMenuAnimates(t *testing.T) {
	a, tt := openTreeAppThemed(t)
	settleMotion(t, tt)
	a.openRel("src/top.go", nil, false)
	a.openRel(".hidden/secret.txt", nil, false)
	settleMotion(t, tt)
	if err := tt.RightClick("secret.txt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("context menu did not animate in")
	}
	settleMotion(t, tt)
	if !tt.HasText("Close Others") {
		t.Fatalf("context menu missing after settle: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("context menu did not animate out")
	}
	settleMotion(t, tt)
	if tt.HasText("Close Others") {
		t.Fatal("context menu residual after exit")
	}
}

func TestMotionTooltipTiming(t *testing.T) {
	if tooltipShowDelay < 700*time.Millisecond || tooltipShowDelay > 1500*time.Millisecond {
		t.Fatalf("tooltip delay = %v, want relaxed (700ms, 1500ms]", tooltipShowDelay)
	}
	for _, th := range []*ui.Theme{vscodeDarkTheme(0), vscodeLightTheme(0)} {
		if th.TooltipDelay != tooltipShowDelay {
			t.Fatalf("theme tooltip delay = %v, want %v", th.TooltipDelay, tooltipShowDelay)
		}
	}
	if motionTooltipFade.Duration != motionFast {
		t.Fatalf("tooltip fade = %v, want %v", motionTooltipFade.Duration, motionFast)
	}
}

func settleMotion(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Advance(motionSlow + motionBase + motionExit + 200*time.Millisecond)
	if tt.Animating() {
		t.Error(" still animating after settle")
	}
	fbAssertUntracked(t, tt)
}

func TestMotionSettingsPanelOpenClose(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	settleMotion(t, tt)
	if !a.settingsOpen.Peek() {
		t.Fatal("settings did not open")
	}
	if !tt.HasText("Editor category") {
		t.Fatalf("settings rail missing; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(50 * time.Millisecond)
	if a.settingsOpen.Peek() {
		t.Fatal("Escape did not close settings state")
	}
	settleMotion(t, tt)
	if tt.HasText("Editor category") {
		t.Fatalf("settings overlay residual after exit; texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("Editor category"); ok {
		t.Fatal("settings panel still findable after exit")
	}
}

func TestMotionPickerOpenClose(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openFilesPicker()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening picker did not animate")
	}
	settleMotion(t, tt)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not open")
	}
	before := tt.Stats()
	for range 3 {
		tt.Frame()
	}
	fbAssertMade(t, "picker idle after enter", before, tt.Stats(), 0)
	if !tt.Focused(locales.PickerPlaceholderFiles()) {
		t.Fatal("picker search field not focused while open")
	}
	a.closePicker()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("closing picker did not animate")
	}
	tt.Advance(50 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("closePicker did not clear picker state")
	}
	settleMotion(t, tt)
	if tt.Focused(locales.PickerPlaceholderFiles()) {
		t.Fatal("picker search field kept focus after exit")
	}
}

func TestMotionSidebarViewSwitchAnimates(t *testing.T) {
	a, tt := openTreeApp(t)
	settleMotion(t, tt)
	a.setActivity("search")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching sidebar to search did not animate")
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, "Explorer"); ok {
		t.Fatal("explorer view still mounted during search enter animation")
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, locales.SearchLabel()); !ok {
		t.Fatal("search view missing during enter animation")
	}
	settleMotion(t, tt)
	if a.activity.Peek() != "search" {
		t.Fatalf("activity = %q, want search", a.activity.Peek())
	}
	a.setActivity("git")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching sidebar to git did not animate")
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, locales.SearchLabel()); ok {
		t.Fatal("search view still mounted during git enter animation")
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, locales.ActivitySourceControl()); !ok {
		t.Fatal("git view missing during enter animation")
	}
	settleMotion(t, tt)
	a.setActivity("explorer")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching sidebar back to explorer did not animate")
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, locales.ActivitySourceControl()); ok {
		t.Fatal("git view still mounted during explorer enter animation")
	}
	if _, ok := tt.AccessByRole(ui.RoleRegion, "Explorer"); !ok {
		t.Fatal("explorer view missing during enter animation")
	}
	settleMotion(t, tt)
	if a.activity.Peek() != "explorer" {
		t.Fatalf("activity = %q, want explorer", a.activity.Peek())
	}
}

func TestMotionSidebarRevealExit(t *testing.T) {
	a, tt := openTreeApp(t)
	settleMotion(t, tt)
	if _, ok := tt.Find("Sidebar"); !ok {
		t.Fatal("sidebar missing at start")
	}
	a.sidebarVisible.Set(false)
	tt.Advance(50 * time.Millisecond)
	if a.sidebarVisible.Peek() {
		t.Fatal("sidebar state still visible after hide")
	}
	settleMotion(t, tt)
	if _, ok := tt.Find("Sidebar"); ok {
		t.Fatal("sidebar residual after exit")
	}
	before := tt.Stats()
	for range 3 {
		tt.Frame()
	}
	fbAssertMade(t, "idle after sidebar exit", before, tt.Stats(), 0)
	a.sidebarVisible.Set(true)
	settleMotion(t, tt)
	if _, ok := tt.Find("Sidebar"); !ok {
		t.Fatal("sidebar did not reveal again")
	}
}

func TestMotionKeybindingsAndBottomPanel(t *testing.T) {
	a, tt := openTreeApp(t)
	settleMotion(t, tt)

	a.openKeybindingsPage()
	settleMotion(t, tt)
	if !a.kbPageOpen.Peek() {
		t.Fatal("keybindings panel did not open")
	}
	tt.Key(0, ui.KeyEscape)
	settleMotion(t, tt)
	if a.kbPageOpen.Peek() {
		t.Fatal("keybindings panel did not close")
	}

	// Activity bar indicator switch settles with zero untracked reads.
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	if err := tt.Click("Source Control"); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)

	// Bottom panel opens, switches tabs smoothly, and collapses away cleanly.
	a.postRun(func() {
		a.showProblems.Set(true)
		a.showErrors.Set(true)
		a.setBottomTab("problems")
	})
	settleMotion(t, tt)
	a.postRun(func() { a.setBottomTab("errors") })
	settleMotion(t, tt)
	a.postRun(func() {
		a.showProblems.Set(false)
		a.showErrors.Set(false)
	})
	settleMotion(t, tt)
	fbAssertUntracked(t, tt)
}

func TestMotionMinimapShowHideAndThumb(t *testing.T) {
	a, tt, _, _ := openLongFileForScrollTest(t)
	if err := a.setUserPref("editorMinimap", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("enabling the minimap did not animate")
	}
	settleMotion(t, tt)
	r, ok := tt.Find("editor-minimap")
	if !ok {
		t.Fatal("minimap not mounted after enter")
	}
	c := a.minimapStateFor(a.groupAt(0))
	if math.Abs(float64(c.sbAlpha-minimapThumbIdleAlpha)) > 0.03 {
		t.Fatalf("initial thumb alpha = %.3f, want idle %.2f", c.sbAlpha, minimapThumbIdleAlpha)
	}

	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.MoveTo(ui.Point{X: r.X + r.W - minimapScrollbarW/2, Y: r.Y + r.H/2})
	tt.Advance(minimapThumbAnimDur + 80*time.Millisecond)
	if math.Abs(float64(c.sbAlpha-minimapThumbHoverAlpha)) > 0.03 {
		t.Fatalf("hover thumb alpha = %.3f, want %.2f", c.sbAlpha, minimapThumbHoverAlpha)
	}

	tt.MoveTo(ui.Point{X: r.X - 40, Y: r.Y + r.H/2})
	tt.Advance(minimapThumbIdleDelay + 20*time.Millisecond)
	tt.Advance(minimapThumbAnimDur + 80*time.Millisecond)
	if math.Abs(float64(c.sbAlpha-minimapThumbIdleAlpha)) > 0.03 {
		t.Fatalf("idle thumb alpha = %.3f, want %.2f", c.sbAlpha, minimapThumbIdleAlpha)
	}

	if err := a.setUserPref("editorMinimap", json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("disabling the minimap did not animate")
	}
	settleMotion(t, tt)
	if _, ok := tt.Find("editor-minimap"); ok {
		t.Fatal("minimap still mounted after exit")
	}
}

func TestMotionMinimapReduceMotionSnaps(t *testing.T) {
	a, tt, _, _ := openLongFileForScrollTest(t)
	tt.SetReduceMotion(true)
	if err := a.setUserPref("editorMinimap", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	if _, ok := tt.Find("editor-minimap"); !ok {
		t.Fatal("minimap not mounted under ReduceMotion")
	}
	if err := a.setUserPref("editorMinimap", json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	if _, ok := tt.Find("editor-minimap"); ok {
		t.Fatal("minimap still mounted after ReduceMotion exit")
	}
}

func TestMotionCapsuleReorderAnimates(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1280)
	openBundleDir(t, a, bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"}))
	openBundleDir(t, a, bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"}))
	openBundleDir(t, a, bundleProjDir(t, "gamma", map[string]string{"g.txt": "g\n"}))
	settleMotion(t, tt)
	if !a.moveProjectShortcut(0, 1) {
		t.Fatal("moveProjectShortcut reported no change")
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("reordering project capsules did not animate")
	}
	settleMotion(t, tt)
}

func TestMotionTreeCollapseReduceMotionSnaps(t *testing.T) {
	a, tt := openTreeApp(t)
	settleMotion(t, tt)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	if !treeFolderExpanded(a, "src") {
		t.Fatal("src did not expand")
	}
	tt.SetReduceMotion(true)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.treeCollapsing) != 0 {
		t.Fatalf("reduce motion still armed tree collapse hold: %v", a.treeCollapsing)
	}
	if treeFolderExpanded(a, "src") {
		t.Fatal("src still expanded after reduce-motion collapse")
	}
	if _, ok := tt.Find("top.go"); ok {
		t.Fatalf("collapsed child still mounted under reduce motion; texts=%q", tt.Texts())
	}
}

func TestMotionSettingsNarrowBreakpointAnimates(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	settleMotion(t, tt)
	tt.Resize(720, 800)
	if !tt.Animating() {
		t.Fatal("narrowing settings across the breakpoint did not animate")
	}
	settleMotion(t, tt)
	if !a.windowNarrow() {
		t.Fatal("window not narrow at 720px")
	}
	tt.Resize(1200, 800)
	if !tt.Animating() {
		t.Fatal("widening settings across the breakpoint did not animate")
	}
	settleMotion(t, tt)
	if a.windowNarrow() {
		t.Fatal("window still narrow at 1200px")
	}
}

func TestMotionCommitCardHeightAnimates(t *testing.T) {
	skipIfShort(t)
	a, tt := openGitFixture(t)
	hash := execGit(t, a.proj.T.RootAbs(), false, "rev-parse", "HEAD")
	a.activity.Set("git")
	a.showCommitStat(hash)
	if !pollUntil(tt, func() bool {
		return !a.gitState.commitStatLoading.Peek() && len(a.gitState.commitFiles.Peek()) > 0
	}) {
		t.Fatalf("commit stat never loaded: %+v", a.gitState.commitFiles.Peek())
	}
	settleMotion(t, tt)
	files := make([]gitsvc.CommitFile, 8)
	for i := range files {
		files[i] = gitsvc.CommitFile{Path: fmt.Sprintf("f%d.txt", i), Status: 'M'}
	}
	a.gitState.commitFiles.Set(files)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("commit card height change did not animate")
	}
	settleMotion(t, tt)
}

func TestMotionSSHPanelFormSwitchAnimates(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfgPath, []byte("Host onlyhost\n    HostName only.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newPanelTestApp(t)
	a.sshConfigPath = cfgPath
	tt := ui.NewTester(a.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Advance(150 * time.Millisecond)
	a.sshOpen.Set(true)
	settleMotion(t, tt)
	if err := tt.Click("Custom…"); err != nil {
		t.Fatalf("Custom… click: %v", err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching SSH list to form did not animate")
	}
	settleMotion(t, tt)
	if !hasPanelText(tt.Texts(), "Identity file") {
		t.Fatalf("form not shown after switch; texts=%q", tt.Texts())
	}
	if err := tt.Click("← Back to hosts"); err != nil {
		t.Fatalf("Back to hosts click: %v", err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching SSH form back to list did not animate")
	}
	settleMotion(t, tt)
}
