package app

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

func TestMotionTokens(t *testing.T) {
	if !(motionMicroDur < motionFast && motionFast < motionBase && motionBase < motionSlow) {
		t.Fatalf("token order: micro=%v fast=%v base=%v slow=%v", motionMicroDur, motionFast, motionBase, motionSlow)
	}
	if motionSlow > 240*time.Millisecond || motionExit >= motionFast {
		t.Fatalf("slow=%v exit=%v fast=%v", motionSlow, motionExit, motionFast)
	}
	for name, tr := range map[string]*ui.Transition{
		"fade":     motionFade,
		"backdrop": motionBackdrop,
		"slide":    motionSlide,
		"dialog":   motionDialog,
		"collapse": motionCollapse,
		"minimap":  motionMinimap,
	} {
		a := tr.Animation
		if a.Duration <= 0 || a.Duration > 240*time.Millisecond {
			t.Errorf("%s duration = %v, want (0, 240ms]", name, a.Duration)
		}
		if tr.ExitDuration <= 0 || tr.ExitDuration >= a.Duration {
			t.Errorf("%s exit = %v, want shorter than enter %v", name, tr.ExitDuration, a.Duration)
		}
		if !tr.Opacity || tr.Size || tr.Position || tr.Width || tr.Height {
			t.Errorf("%s must keep layout size/position off: %+v", name, *tr)
		}
	}
	for name, anim := range map[string]ui.Animation{
		"snappy": motionSpringSnappy,
		"gentle": motionSpringGentle,
	} {
		if anim.Duration != 0 {
			t.Errorf("%s spring must have Duration=0, got %v", name, anim.Duration)
		}
		if st := anim.Spring.SettleTime(); st <= 0 || st > 450*time.Millisecond {
			t.Errorf("%s spring SettleTime = %v, want (0, 450ms]", name, st)
		}
	}
	if !motionSlide.Pose || !motionPop.Pose || !motionDialog.Pose || !motionChevron.Pose {
		t.Error("slide/pop/dialog/chevron must animate pose")
	}
	if !motionMicro.Colors || !motionMicro.Animation.Oklab {
		t.Error("motionMicro must animate colors in Oklab")
	}
	if !motionTheme.Colors || !motionTheme.Shadow {
		t.Error("motionTheme must animate colors and shadows")
	}
	if !motionSelected.Colors || !motionSelected.Animation.Oklab || motionSelected.Match != nil {
		t.Errorf("motionSelected must animate the component's own colors without Match: %+v", *motionSelected)
	}
	if !motionPaneOpen.Pose || !motionPaneOpen.Opacity || motionPaneOpen.Animation.Duration <= 0 {
		t.Errorf("motionPaneOpen must fade and pose new panes: %+v", *motionPaneOpen)
	}
	if !motionFade.Colors || !motionSlide.Colors || !motionCollapse.Colors || !motionCollapseFast.Colors {
		t.Error("fade/slide/collapse presets must crossfade theme colors")
	}
	if !motionDialogHeight.Height || !motionDialogHeight.Colors || !motionDialogHeight.Shadow {
		t.Errorf("motionDialogHeight must animate height + theme colors/shadows: %+v", *motionDialogHeight)
	}
	if !motionMinimap.Colors || !motionMinimap.Opacity || !motionMinimap.Pose || motionMinimap.Height {
		t.Errorf("motionMinimap must fade/collapse/theme without a height track: %+v", *motionMinimap)
	}
}

func TestMotionSplitOpenAnimates(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	settleMotion(t, tt)
	a.splitEditorRight()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("splitting the editor did not animate")
	}
	settleMotion(t, tt)
	if a.groupCount() != 2 {
		t.Fatalf("groups = %d, want 2", a.groupCount())
	}
	if got := a.layout.Ratio.Peek(); got < 49 || got > 51 {
		t.Fatalf("split ratio settled at %v, want 50", got)
	}
}

func TestMotionMarkdownPreviewSideCloseAnimates(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	settleMotion(t, tt)
	a.openRel("note.md", nil, false)
	settleMotion(t, tt)
	a.openMarkdownPreviewToSide()
	settleMotion(t, tt)
	if a.groupCount() != 2 {
		t.Fatalf("groups after side preview = %d, want 2", a.groupCount())
	}
	right := a.groupAt(1)
	start, ok := a.groupContents[right.ID]
	if !ok || !start.Valid() {
		t.Fatal("side preview content not mounted")
	}
	startW := start.Bounds().W
	if startW <= 0 {
		t.Fatalf("side preview width = %v, want > 0", startW)
	}
	a.closeMarkdownPreviewFor("note.md")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("closing the side preview did not animate")
	}
	tt.Advance(70 * time.Millisecond)
	if a.groupCount() != 2 {
		t.Fatalf("side preview closed before the retract finished: groups=%d", a.groupCount())
	}
	mid, ok := a.groupContents[right.ID]
	if !ok || !mid.Valid() {
		t.Fatal("retracting preview content unmounted mid-animation")
	}
	if midW := mid.Bounds().W; midW >= startW || midW <= 0 {
		t.Fatalf("retracting preview width = %v, want between 0 and %v", midW, startW)
	}
	settleMotion(t, tt)
	if a.groupCount() != 1 {
		t.Fatalf("groups after retract = %d, want 1", a.groupCount())
	}
	if got := a.focusedGroupPeek().activeRel(); got != "note.md" {
		t.Fatalf("focused file after retract = %q, want note.md", got)
	}
}

func TestMotionMarkdownPreviewSwitchesWithoutPaneFlash(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	settleMotion(t, tt)
	a.openRel("note.md", nil, false)
	settleMotion(t, tt)
	a.setMarkdownPreview(true)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("opening the Markdown preview pane should not animate the whole editor pane")
	}
	if !tt.HasText("HelloTitle") {
		t.Fatalf("preview content missing; texts=%q", tt.Texts())
	}
	a.setMarkdownPreview(false)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("closing the Markdown preview pane should not animate the whole editor pane")
	}
	settleMotion(t, tt)
	a.openMarkdownPreviewToSide()
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening the Markdown preview to the side did not animate the new pane")
	}
	settleMotion(t, tt)
}

func TestMotionPreviewReplacementStaysInSlot(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	settleMotion(t, tt)
	a.openPreviewRel("note.md", nil)
	settleMotion(t, tt)
	a.openPreviewRel("src/sub/deep.go", nil)
	tt.Frame()
	g := a.groupAt(0)
	el := a.tabChips[g.ID][fileGroupTab("src/sub/deep.go").ID]
	if !el.Valid() {
		t.Fatal("replacement preview tab not mounted")
	}
	start := el.Bounds()
	settleMotion(t, tt)
	end := el.Bounds()
	if start.X-end.X > 12 {
		t.Fatalf("replacement preview tab entered too far from its slot: start=%v end=%v", start, end)
	}
}

func TestMotionSearchPreviewContentSwitchAnimates(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	settleMotion(t, tt)
	a.activateSearchRow(searchRow{Rel: "src/sub/deep.go", Line: 1})
	settleMotion(t, tt)
	root := a.layout
	g := findEditorGroup(a.layout, a.searchPreviewGroupID)
	if root == nil || g == nil || a.searchPreviewGroupID == 0 {
		t.Fatal("search preview pane was not created")
	}
	a.activateSearchRow(searchRow{Rel: "README.md", Line: 1})
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching the file in the search preview pane did not animate its content")
	}
	settleMotion(t, tt)
	if a.layout != root || findEditorGroup(a.layout, a.searchPreviewGroupID) != g {
		t.Fatal("content switch rebuilt the search preview pane")
	}
}

func TestMotionSearchJumpAnimatesSameFileLocation(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 220; i++ {
		if i == 20 || i == 190 {
			b.WriteString("needle here\n")
		} else {
			b.WriteString("padding line\n")
		}
	}
	a, tt, _ := openBatch20App(t, map[string]string{"long.go": b.String()})
	a.openRel("long.go", nil, false)
	settleMotion(t, tt)
	a.activateSearchRow(searchRow{Rel: "long.go", Line: 20, Len: 6})
	settleMotion(t, tt)
	d, ok := a.bufs.Get("long.go")
	if !ok || d.State == nil {
		t.Fatal("long.go state missing")
	}
	a.activateSearchRow(searchRow{Rel: "long.go", Line: 190, Len: 6})
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("jumping to another match in the same file did not animate")
	}
	if len(d.State.LineBackgrounds) == 0 {
		t.Fatal("search jump target line pulse missing")
	}
	tt.Advance(60 * time.Millisecond)
	midY := d.State.ScrollY()
	if midY <= 0 {
		t.Fatal("search jump did not glide the viewport mid-animation")
	}
	settleMotion(t, tt)
	if d.State.SelectedText() != "needle" {
		t.Fatalf("selected text after jump = %q, want needle", d.State.SelectedText())
	}
	finalY := d.State.ScrollY()
	if finalY <= 0 {
		t.Fatalf("scrollY = %v after jumping to line 190, want scrolled", finalY)
	}
	if midY >= finalY {
		t.Fatalf("search jump snapped instantly: midY=%v finalY=%v", midY, finalY)
	}
	if len(d.State.LineBackgrounds) != 0 {
		t.Fatal("search jump target pulse did not clear after settling")
	}
}

func TestMotionSearchJumpAnimatesInSidePane(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 220; i++ {
		if i == 20 || i == 190 {
			b.WriteString("needle here\n")
		} else {
			b.WriteString("padding line\n")
		}
	}
	a, tt, _ := openBatch20App(t, map[string]string{
		"main.go": "package main\n",
		"long.go": b.String(),
	})
	a.openRel("main.go", nil, false)
	settleMotion(t, tt)
	a.activateSearchRow(searchRow{Rel: "long.go", Line: 20, Len: 6})
	settleMotion(t, tt)
	if a.groupCount() != 2 || a.searchPreviewGroupID == 0 {
		t.Fatalf("side pane not open: groups=%d id=%d", a.groupCount(), a.searchPreviewGroupID)
	}
	g := findEditorGroup(a.layout, a.searchPreviewGroupID)
	st := a.stateForGroupRel(g, "long.go")
	if st == nil {
		t.Fatal("side pane state missing")
	}
	a.activateSearchRow(searchRow{Rel: "long.go", Line: 190, Len: 6})
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("same-file search jump in side pane did not animate")
	}
	if len(st.LineBackgrounds) == 0 {
		t.Fatal("side pane search jump target pulse missing")
	}
	settleMotion(t, tt)
	if st.SelectedText() != "needle" {
		t.Fatalf("side pane selected text = %q, want needle", st.SelectedText())
	}
	if st.ScrollY() <= 0 {
		t.Fatalf("side pane scrollY = %v after jump to line 190, want scrolled", st.ScrollY())
	}
}

func TestMotionFindBarReopensAnimates(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	settleMotion(t, tt)
	doc, _ := a.bufs.Get("src/sub/deep.go")
	if doc == nil || doc.State == nil {
		t.Fatal("doc not open")
	}
	a.editorEl.Focus()
	tt.Frame()
	findMods, findKey := firstDefaultShortcut(t, editor.Find)
	for range 2 {
		tt.Key(findMods, findKey)
		tt.Frame()
		if !tt.Animating() {
			t.Fatal("opening the Find bar did not animate")
		}
		settleMotion(t, tt)
		tt.Key(0, ui.KeyEscape)
		settleMotion(t, tt)
		if a.editorTopBarOpen(doc.State) {
			t.Fatal("Escape did not close the Find bar")
		}
	}
}

func TestMotionSettingsScopeAndCategorySwitchAnimate(t *testing.T) {
	a, tt, _, _ := openPanelProjectApp(t, "")
	panelOpen(t, tt)
	settleMotion(t, tt)
	if err := tt.Click("Folder"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching the settings scope did not animate")
	}
	settleMotion(t, tt)
	if err := tt.Click("User"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching the settings scope back did not animate")
	}
	settleMotion(t, tt)
	if err := tt.Click("Appearance category"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching the settings category did not animate")
	}
	settleMotion(t, tt)
	if a.panelState().cat.Peek() != settingsCategoryAppearance {
		t.Fatalf("settings category = %q, want appearance", a.panelState().cat.Peek())
	}
}

func TestMotionLanguagePickerTogglesClosed(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/top.go", nil, false)
	settleMotion(t, tt)
	a.changeLanguageMode()
	tt.Frame()
	if !a.pickerOpen.Peek() || a.pickerMode.Peek() != "language" {
		t.Fatalf("language picker did not open: open=%v mode=%q", a.pickerOpen.Peek(), a.pickerMode.Peek())
	}
	a.changeLanguageMode()
	tt.Frame()
	if a.pickerOpen.Peek() {
		t.Fatal("second language-picker trigger did not close the panel")
	}
	settleMotion(t, tt)
}

func TestMotionProjectCapsuleSwitchAnimates(t *testing.T) {
	a, tt := newBundleTesterApp(t, 1280)
	alpha := bundleProjDir(t, "alpha", map[string]string{"a.txt": "a\n"})
	beta := bundleProjDir(t, "beta", map[string]string{"b.txt": "b\n"})
	openBundleDir(t, a, alpha)
	settleMotion(t, tt)
	openBundleDir(t, a, beta)
	settleMotion(t, tt)
	if err := tt.Click("alpha"); err != nil {
		t.Fatalf("click alpha shortcut: %v", err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching the top project shortcut did not animate")
	}
	settleMotion(t, tt)
	if a.activeBundle == nil || bundleDisplayName(a.activeBundle) != "alpha" {
		t.Fatalf("shortcut switch did not activate alpha")
	}
}

func TestMotionFloatingTabStateRepaintsGroup(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel(".hidden/secret.txt", nil, false)
	settleMotion(t, tt)
	g := a.groupAt(0)
	before, contentVer := g.tabVer.Peek(), g.Ver.Peek()
	a.toggleTabPreview(".hidden/secret.txt")
	tt.Frame()
	if g.tabVer.Peek() == before {
		t.Fatal("floating a tab did not repaint its group's tab strip")
	}
	if g.Ver.Peek() != contentVer {
		t.Fatal("floating a tab rebuilt the pane content")
	}
	settleMotion(t, tt)
	before = g.tabVer.Peek()
	a.toggleTabPreview(".hidden/secret.txt")
	tt.Frame()
	if g.tabVer.Peek() == before {
		t.Fatal("pinning a tab did not repaint its group's tab strip")
	}
	settleMotion(t, tt)
}

func TestMotionTabsAndToastAnimate(t *testing.T) {
	a, tt := openTabDragApp(t, "main.go")
	settleMotion(t, tt)
	a.openRel("note.md", nil, false)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("opening a tab did not animate")
	}
	settleMotion(t, tt)
	g := a.groupAt(0)
	a.closeTabInGroup(g, fileGroupTab("note.md").ID)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("closing a tab did not animate")
	}
	settleMotion(t, tt)

	id := a.viewCtx.AddToast(ui.Toast{Title: "motion toast"})
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("toast enter did not animate")
	}
	settleMotion(t, tt)
	if !tt.HasText("motion toast") {
		t.Fatal("toast missing after enter")
	}
	a.viewCtx.CloseToast(id)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("toast exit did not animate")
	}
	settleMotion(t, tt)
	if tt.HasText("motion toast") {
		t.Fatal("toast residual after exit")
	}
}

func TestMotionThemeModeControlSettles(t *testing.T) {
	_, tt, _ := openSettingsApp(t)
	tt.Key(ui.Cmd, ui.KeyComma)
	settleMotion(t, tt)
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("click theme option: %v", err)
	}
	settleMotion(t, tt)
	tt.SetReduceMotion(true)
	if err := tt.Click("Light"); err != nil {
		t.Fatalf("click Light with reduce motion: %v", err)
	}
	settleMotion(t, tt)
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("click Dark with reduce motion: %v", err)
	}
	settleMotion(t, tt)
}

func TestMotionTreeExpandAnimates(t *testing.T) {
	a, tt := openTreeApp(t)
	settleMotion(t, tt)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	early, ok := tt.Find("top.go")
	if !ok {
		t.Fatal("top.go not mounted right after expanding src")
	}
	if !tt.Animating() {
		t.Fatal("expanding a file tree folder did not animate")
	}
	settleMotion(t, tt)
	if !treeFolderExpanded(a, "src") || !tt.HasExactText("top.go") {
		t.Fatalf("src should be expanded; open=%v texts=%q", a.treeOpen.PeekKeys(), tt.Texts())
	}
	settled, ok := tt.Find("top.go")
	if !ok {
		t.Fatal("top.go missing after settling")
	}
	if early.Y >= settled.Y-0.5 {
		t.Fatalf("entering tree row did not expand in place: earlyY=%.2f settledY=%.2f", early.Y, settled.Y)
	}
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("collapsing a file tree folder did not animate")
	}
	settleMotion(t, tt)
	if treeFolderExpanded(a, "src") {
		t.Fatal("src should be collapsed")
	}
}

func TestMotionTreeLargeCollapseAnimatesChildrenOut(t *testing.T) {
	dir := tempDirRetry(t)
	big := filepath.Join(dir, "big")
	if err := os.MkdirAll(big, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 80 {
		if err := os.WriteFile(filepath.Join(big, fmt.Sprintf("f%03d.txt", i)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 12 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("z%02d.txt", i)), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	t.Cleanup(tt.Close)
	tt.Advance(200 * time.Millisecond)
	waitTreePrefetched(t, tt, a)
	settleMotion(t, tt)
	if err := tt.Click("big"); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	full, ok := tt.Find("f005.txt")
	if !ok || full.H <= 1 {
		t.Fatalf("f005.txt before collapse = %+v ok=%v", full, ok)
	}
	if err := tt.Click("big"); err != nil {
		t.Fatal(err)
	}
	if a.treeOpen.PeekHas("big") {
		t.Fatal("big should be collapsed logically at once")
	}
	if !tt.Animating() {
		t.Fatal("collapsing a file tree folder did not animate")
	}
	tt.Advance(32 * time.Millisecond)
	mid, ok := tt.Find("f005.txt")
	if !ok {
		t.Fatal("collapsing child row vanished instead of folding out")
	}
	if mid.Y >= full.Y-0.5 {
		t.Fatalf("collapsing child row did not move up: fullY=%.2f midY=%.2f", full.Y, mid.Y)
	}
	settleMotion(t, tt)
	if _, ok := tt.Find("f005.txt"); ok || tt.HasExactText("f005.txt") {
		t.Fatal("collapsed child row still present after animation")
	}
	if got := len(a.visibleTreeNodes()); got == 0 || tt.HasExactText("f000.txt") {
		t.Fatalf("collapsed subtree rows still visible; nodes=%d texts=%q", got, tt.Texts())
	}
	if !tt.HasExactText("z05.txt") {
		t.Fatal("row below the collapsed folder missing after animation")
	}
	if len(a.treeCollapsing) != 0 {
		t.Fatalf("collapse animation state stuck: %v", a.treeCollapsing)
	}
}

func TestMotionTreeChevronRotatesWithCollapse(t *testing.T) {
	a, tt := openTreeApp(t)
	waitTreePrefetched(t, tt, a)
	settleMotion(t, tt)
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	settleMotion(t, tt)
	rect, ok := tt.Find("src")
	if !ok {
		t.Fatal("src row not found")
	}
	// Sample the 16px chevron box left of the folder icon.
	sample := func() []uint8 {
		img := tt.Image()
		x0, x1 := max(int(rect.X)+8, img.Bounds().Min.X), min(int(rect.X)+24, img.Bounds().Max.X)
		y0, y1 := max(int(rect.Y), img.Bounds().Min.Y), min(int(rect.Y+rect.H), img.Bounds().Max.Y)
		var out []uint8
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				r, g, b, al := img.At(x, y).RGBA()
				out = append(out, uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(al>>8))
			}
		}
		return out
	}
	openPixels := sample()
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	if a.treeOpen.PeekHas("src") {
		t.Fatal("src should be collapsed logically at once")
	}
	tt.Advance(48 * time.Millisecond)
	if !a.treeViewOpen.PeekHas("src") {
		t.Fatal("expected src to remain in treeViewOpen mid-collapse")
	}
	// treeViewNodeAt must keep matching ui.Tree's rows while children animate out.
	viewNodes := a.visibleTreeNodesFor(a.treeViewOpen)
	if len(viewNodes) <= len(a.visibleTreeNodes()) {
		t.Fatalf("expected collapsing children in treeViewOpen: view=%d logical=%d", len(viewNodes), len(a.visibleTreeNodes()))
	}
	for i, want := range viewNodes {
		got, ok := a.treeViewNodeAt(i)
		if !ok || got.Rel != want.Rel {
			t.Fatalf("treeViewNodeAt(%d) = (%+v, %v), want %q", i, got, ok, want.Rel)
		}
	}
	midPixels := sample()
	diff := 0
	for i := range openPixels {
		if openPixels[i] != midPixels[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Fatal("chevron did not start rotating while folder list was still collapsing")
	}
	settleMotion(t, tt)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %+v", u)
	}
}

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
