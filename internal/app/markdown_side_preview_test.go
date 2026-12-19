package app

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vsgo/internal/buffers"
)

// Ctrl+Shift+V side preview: a lone group splits right, the source
// stays left, and the new group holds only the preview tab.
func TestMarkdownPreviewToSideSingleGroup(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("note.md", nil, false)
	tt.Advance(150 * time.Millisecond)

	if !a.runCommandByID("editor.action.markdownPreviewToSide") {
		t.Fatal("markdownPreviewToSide not registered")
	}
	tt.Advance(200 * time.Millisecond)
	if n := a.groupCount(); n != 2 {
		t.Fatalf("group count = %d, want 2 after side preview", n)
	}
	left, right := a.groupAt(0), a.groupAt(1)
	if _, ok := left.fileTab("note.md"); !ok {
		t.Fatalf("left group lost the source tab: %+v", left.Tabs)
	}
	rt, ok := right.activeTab()
	if !ok || rt.Kind != tabMDPreview || rt.Rel != "note.md" {
		t.Fatalf("right active tab = %+v ok=%v, want md preview of note.md", rt, ok)
	}
	if a.focusedGroupPeek() != right {
		t.Fatal("side preview group should be focused")
	}
	// Preview tabs carry no "← Editor" back button (closing the tab
	// or toggling must never strand a blank group).
	if tt.HasText("← Editor") {
		t.Fatalf("side preview should not show a back button; texts=%q", tt.Texts())
	}
	if !tt.HasText("HelloTitle") {
		t.Fatalf("side preview should render the heading; texts=%q", tt.Texts())
	}

	// Toggling again closes the side preview and restores one group.
	a.runCommandByID("editor.action.markdownPreviewToSide")
	tt.Advance(200 * time.Millisecond)
	if n := a.groupCount(); n != 1 {
		t.Fatalf("group count = %d after toggle off, want 1", n)
	}
	for _, g := range a.leafGroups() {
		if len(g.Tabs) == 0 {
			t.Fatal("blank group left behind after side preview close")
		}
	}
	if got := a.focusedGroupPeek().activeRel(); got != "note.md" {
		t.Fatalf("focus after close = %q, want note.md source", got)
	}
}

func TestMarkdownPreviewToSideNonMarkdownRefused(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	tt.Advance(150 * time.Millisecond)
	if !a.runCommandByID("editor.action.markdownPreviewToSide") {
		t.Fatal("markdownPreviewToSide not registered")
	}
	tt.Advance(100 * time.Millisecond)
	if n := a.groupCount(); n != 1 {
		t.Fatalf("non-Markdown split the layout: %d groups", n)
	}
	if len(a.markdownPreviewRels()) != 0 {
		t.Fatalf("non-Markdown created preview tabs: %v", a.markdownPreviewRels())
	}
}

// Switching modes from an open side preview leaves the newly opened
// mode alive while the old side pane retracts.
func TestMarkdownPreviewSideSwitchToTabRetainsNewPreview(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	settleMotion(t, tt)
	a.openRel("note.md", nil, false)
	settleMotion(t, tt)
	a.openMarkdownPreviewToSide()
	settleMotion(t, tt)
	a.applyMarkdownPreviewModeChoice("tab")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("switching from side preview did not retract the side pane")
	}
	settleMotion(t, tt)
	if n := a.groupCount(); n != 1 {
		t.Fatalf("groups after mode switch = %d, want 1", n)
	}
	if got := a.markdownPreviewOpenMode("note.md"); got != "tab" {
		t.Fatalf("preview mode after switch = %q, want tab", got)
	}
	if !tt.HasText("HelloTitle") {
		t.Fatalf("new tab preview missing after retract; texts=%q", tt.Texts())
	}
}

// Closing a side preview by its tab button retracts the pane too.
func TestMarkdownPreviewSideTabCloseRetracts(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	settleMotion(t, tt)
	a.openRel("note.md", nil, false)
	settleMotion(t, tt)
	a.openMarkdownPreviewToSide()
	settleMotion(t, tt)
	right := a.groupAt(1)
	a.closeTabInGroup(right, markdownPreviewGroupTab("note.md").ID)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("closing the preview tab did not retract the side pane")
	}
	settleMotion(t, tt)
	if n := a.groupCount(); n != 1 {
		t.Fatalf("groups after closing preview tab = %d, want 1", n)
	}
}

// With groups already present, side preview opens in the focused
// group instead of splitting again.
func TestMarkdownPreviewToSideExistingSplit(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("main.go", nil, false)
	a.openRel("note.md", nil, false)
	a.openRel("main.go", nil, false)
	a.splitEditorRight() // right group: main.go copy, focused
	tt.Advance(150 * time.Millisecond)
	a.openRel("note.md", nil, false) // right group: note.md active
	a.runCommandByID("editor.action.markdownPreviewToSide")
	tt.Advance(200 * time.Millisecond)
	if n := a.groupCount(); n != 2 {
		t.Fatalf("group count = %d, want 2 (no new split)", n)
	}
	right := a.groupAt(1)
	if _, ok := right.findTab(markdownPreviewGroupTab("note.md").ID); !ok {
		t.Fatalf("right tabs = %+v, want md:note.md preview", right.Tabs)
	}
	if got := a.markdownPreviewOpenMode("note.md"); got != "tab" && got != "side" {
		t.Fatalf("open mode = %q, want a preview mode", got)
	}
}

// Whole-pane preview round trip: after toggling off, the editor
// surface is mounted again (source text visible, no preview chrome).
func TestMarkdownPanePreviewRoundTripRestoresEditor(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("note.md", nil, false)
	tt.Advance(150 * time.Millisecond)
	a.toggleMarkdownPreview()
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("← Editor") {
		t.Fatalf("pane preview chrome missing; texts=%q", tt.Texts())
	}
	a.toggleMarkdownPreview()
	g := a.groupAt(0)
	if !pollUntil(tt, func() bool {
		if tt.HasText("← Editor") {
			return false
		}
		el, ok := a.editorEls[g.ID]
		return ok && el.Valid()
	}) {
		t.Fatalf("editor did not remount after pane preview; texts=%q", tt.Texts())
	}
	if a.mdPreview.Peek() {
		t.Fatal("mdPreview still on after round trip")
	}
}

// Eye button toggles per markdownPreviewMode (default tab), the ▾
// menu switches modes, and the split icon is a one-click side toggle.
func TestMarkdownPreviewEyeMenuAndSplitIcon(t *testing.T) {
	dir := writeViewsFixture(t)
	a, tt := openViewsApp(t, dir)
	a.openRel("note.md", nil, false)
	tt.Advance(200 * time.Millisecond)

	click := func(label string) {
		t.Helper()
		var err error
		for range 30 {
			if err = tt.Click(label); err == nil {
				return
			}
			tt.Frame()
		}
		t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
	}

	// Each icon sits in the middle of its button: a button's default
	// 14 DIP side padding would push a 15 DIP icon off center.
	for _, pair := range [][2]string{
		{"md-eye", "md-eye-icon"},
		{"md-eye-menu", "md-eye-menu-icon"},
		{"md-split", "md-split-icon"},
	} {
		btn, ok := tt.Find(pair[0])
		ic, okIcon := tt.Find(pair[1])
		if !ok || !okIcon {
			t.Fatalf("%s / %s not laid out: btn %+v ok=%v, icon %+v ok=%v", pair[0], pair[1], btn, ok, ic, okIcon)
		}
		if dx := (btn.X + btn.W/2) - (ic.X + ic.W/2); math.Abs(float64(dx)) > 1 {
			t.Errorf("%s icon is %.1f DIP off center horizontally (button %+v, icon %+v)", pair[0], dx, btn, ic)
		}
		if dy := (btn.Y + btn.H/2) - (ic.Y + ic.H/2); math.Abs(float64(dy)) > 1 {
			t.Errorf("%s icon is %.1f DIP off center vertically (button %+v, icon %+v)", pair[0], dy, btn, ic)
		}
	}

	// Eye: default mode is tab, so the first click opens a preview tab.
	click("md-eye")
	if !pollUntil(tt, func() bool { return slices.Contains(a.markdownPreviewRels(), "note.md") }) {
		t.Fatalf("eye click did not open the remembered (tab) preview; tabs=%v", a.markdownPreviewRels())
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("HelloTitle") {
		t.Fatalf("eye preview should render; texts=%q", tt.Texts())
	}
	// Eye again closes it.
	click("md-eye")
	if !pollUntil(tt, func() bool { return !slices.Contains(a.markdownPreviewRels(), "note.md") }) {
		t.Fatalf("second eye click did not close the preview; tabs=%v", a.markdownPreviewRels())
	}

	// ▾ menu lists all three modes; choosing one remembers + opens it.
	click("md-eye-menu")
	tt.Advance(150 * time.Millisecond)
	if tt.Menu() != nil {
		t.Fatalf("mode menu should be drawn in the window, not a system menu: %q", tt.Menu())
	}
	for _, want := range []string{"Preview in Editor", "Preview in New Tab", "Preview to the Side"} {
		if !tt.HasText(want) {
			t.Fatalf("eye menu missing %q; texts=%q", want, tt.Texts())
		}
	}
	// Drawn below the ▾ and lined up with its end, not the eye's.
	if btn, ok := tt.Find("md-eye-menu"); ok {
		if row, ok := tt.Find("Preview in Editor"); ok {
			if row.Y < btn.Y+btn.H {
				t.Fatalf("menu opens above its button: row %+v, button %+v", row, btn)
			}
			if d := row.X + row.W - (btn.X + btn.W); d < -10 || d > 6 {
				t.Fatalf("menu not lined up with the button's end: row right %.1f, button right %.1f", row.X+row.W, btn.X+btn.W)
			}
		}
	}
	if err := tt.Click("Preview in Editor"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	if !a.mdPreview.Peek() {
		t.Fatal("menu choice did not open the pane preview")
	}
	if got := a.settings.MarkdownPreviewMode; got != "pane" {
		t.Fatalf("remembered mode = %q, want pane", got)
	}
	// Eye closes the pane preview (remembered mode now pane).
	click("md-eye")
	if !pollUntil(tt, func() bool { return !a.mdPreview.Peek() }) {
		t.Fatal("eye click did not close the pane preview")
	}

	// Split icon is a plain editor split: it never opens a preview.
	click("md-split")
	tt.Advance(200 * time.Millisecond)
	if n := a.groupCount(); n != 2 {
		t.Fatalf("split icon groups = %d, want 2", n)
	}
	if slices.Contains(a.markdownPreviewRels(), "note.md") {
		t.Fatalf("split icon opened a preview tab; tabs=%v", a.markdownPreviewRels())
	}
	if open := a.markdownPreviewOpenMode("note.md"); open != "" {
		t.Fatalf("split icon opened a %q preview, want none", open)
	}
	a.closeGroup(a.groupAt(1))
	if !pollUntil(tt, func() bool { return a.groupCount() == 1 }) {
		t.Fatalf("closing the split group left %d groups", a.groupCount())
	}

	// Non-Markdown files show neither icon.
	a.openRel("main.go", nil, false)
	tt.Advance(200 * time.Millisecond)
	for _, label := range []string{"md-eye", "md-split"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("%s button visible for non-Markdown main.go", label)
		}
	}
}

func TestMarkdownPreviewModeSetting(t *testing.T) {
	tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	if got := a.effectiveMarkdownPreviewMode(); got != "tab" {
		t.Fatalf("default mode = %q, want tab", got)
	}
	f, ok := fieldOf("markdownPreviewMode")
	if !ok || f.Kind != settingsKindEnum || f.Category != settingsCategoryEditor || f.Folder {
		t.Fatalf("schema field = %+v ok=%v, want editor enum, non-folder", f, ok)
	}
	if !slices.Equal(f.Options, []string{"pane", "tab", "side"}) {
		t.Fatalf("options = %v, want [pane tab side]", f.Options)
	}
	if err := a.setUserPref("markdownPreviewMode", json.RawMessage(`"side"`)); err != nil {
		t.Fatal(err)
	}
	if a.settings.MarkdownPreviewMode != "side" || a.effectiveMarkdownPreviewMode() != "side" {
		t.Fatalf("side choice not recorded: %q effective %q", a.settings.MarkdownPreviewMode, a.effectiveMarkdownPreviewMode())
	}
	// Unknown values normalize back to the default (tab).
	if err := a.setUserPref("markdownPreviewMode", json.RawMessage(`"bogus"`)); err != nil {
		t.Fatal(err)
	}
	if got := a.effectiveMarkdownPreviewMode(); got != "tab" {
		t.Fatalf("bogus mode effective = %q, want tab", got)
	}
}

func TestMarkdownPreviewImageLoads(t *testing.T) {
	dir := writeViewsFixture(t) // contains pic.png at the root
	a, tt := openViewsApp(t, dir)
	d := a.openRel("note.md", nil, false)
	if d == nil {
		t.Fatal("openRel note.md nil")
	}
	tt.Advance(100 * time.Millisecond)
	opts := a.markdownOptions(d, nil)
	if opts.LoadImage == nil {
		t.Fatal("LoadImage nil for a local project doc")
	}
	src, err := opts.LoadImage("pic.png")
	if err != nil {
		t.Fatalf("LoadImage(pic.png): %v", err)
	}
	if src == nil {
		t.Fatal("LoadImage(pic.png) returned a nil source")
	}
	if _, err := opts.LoadImage("missing.png"); err == nil {
		t.Fatal("LoadImage(missing.png) should error")
	}
	// Subdirectory docs resolve images against their own folder.
	sub := &buffers.Doc{Rel: "docs/note.md"}
	if got, want := a.markdownImageDir(sub), filepath.Join(dir, "docs"); got != want {
		t.Fatalf("image dir = %q, want %q", got, want)
	}
	// No local project root: no image loading, no crash.
	bare := &App{}
	if got := bare.markdownImageDir(d); got != "" {
		t.Fatalf("bare app image dir = %q, want empty", got)
	}
}

func TestMarkdownRelativeRel(t *testing.T) {
	cases := []struct {
		from, dest, want string
		ok               bool
	}{
		{"note.md", "./other.md", "other.md", true},
		{"docs/note.md", "../other.md", "other.md", true},
		{"docs/note.md", "./sub/x.md#head", "docs/sub/x.md", true},
		{"docs/note.md", "y.md?a=1", "docs/y.md", true},
		{"note.md", "#anchor", "", false},
		{"docs/note.md", "../../escape.md", "", false},
		{"note.md", "/abs.md", "", false},
		{"note.md", "https://example.com/x.md", "", false},
		{"note.md", "", "", false},
	}
	for _, c := range cases {
		got, ok := markdownRelativeRel(c.from, c.dest)
		if ok != c.ok || got != c.want {
			t.Errorf("markdownRelativeRel(%q,%q) = %q,%v want %q,%v", c.from, c.dest, got, ok, c.want, c.ok)
		}
	}
}

func TestMarkdownLinkHandling(t *testing.T) {
	dir := writeViewsFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "other.md"), []byte("# OtherTitle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "deep.md"), []byte("# Deep\n\n[up](../other.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt := openViewsApp(t, dir)
	d := a.openRel("docs/deep.md", nil, false)
	if d == nil {
		t.Fatal("openRel docs/deep.md nil")
	}
	tt.Advance(100 * time.Millisecond)

	var anchored string
	scroll := func(name string) bool { anchored = name; return true }
	a.handleMarkdownLink(d, scroll, "#target")
	if anchored != "#target" {
		t.Fatalf("anchor not routed to scroll: %q", anchored)
	}

	var opened []string
	old := markdownOpenURL
	markdownOpenURL = func(url string) { opened = append(opened, url) }
	t.Cleanup(func() { markdownOpenURL = old })
	a.handleMarkdownLink(d, scroll, "https://example.com/x")
	a.handleMarkdownLink(d, scroll, "mailto:a@b.c")
	if len(opened) != 2 || opened[0] != "https://example.com/x" || opened[1] != "mailto:a@b.c" {
		t.Fatalf("external links = %v", opened)
	}

	// Relative link resolves against the doc's folder and opens.
	a.handleMarkdownLink(d, scroll, "../other.md")
	tt.Advance(150 * time.Millisecond)
	if _, ok := a.bufs.Get("other.md"); !ok {
		t.Fatal("../other.md did not open other.md")
	}
	if got := a.focusedGroupPeek().activeRel(); got != "other.md" {
		t.Fatalf("focused rel = %q, want other.md", got)
	}

	// Root escapes are refused silently.
	a.handleMarkdownLink(d, scroll, "../../escape.md")
	if _, ok := a.bufs.Get("../escape.md"); ok {
		t.Fatal("escape link opened a file outside the project")
	}
}
