package app

import (
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// the settings rail's selected row must not hover to the
// same chrome grey an unselected row shows.
func TestStateHoverColorPanelNav(t *testing.T) {
	navOn := stateHoverColor(true, colButtonHover)
	if navOn != colButtonHover || navOn == colChromeHover {
		t.Errorf("settings rail selected hover = %v, want colButtonHover distinct from chrome hover", navOn)
	}
	if got := stateHoverColor(false, colButtonHover); got != colChromeHover {
		t.Errorf("settings rail unselected hover = %v, want colChromeHover", got)
	}
}

// Hovering the active tab must keep its selected surface: clicking a
// tab leaves the pointer over it, and greying it out reads as "not
// switched".
func TestActiveTabHoverKeepsSelectedSurface(t *testing.T) {
	skipIfShort(t)
	a, tt := openTabDragApp(t, "main.go", "note.md")
	settleMotion(t, tt)
	g := a.groupAt(0)
	active, ok := a.tabChips[g.ID][fileGroupTab("note.md").ID]
	if !ok || !active.Valid() {
		t.Fatal("active tab chip missing")
	}
	r := active.Bounds()
	sample := func() color.RGBA {
		img := tt.Image()
		return img.RGBAAt(int(r.X+r.W-10), int(r.Y+4))
	}
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	settleMotion(t, tt)
	rest := sample()
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	settleMotion(t, tt)
	got := sample()
	absInt := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	diff := absInt(int(got.R)-int(rest.R)) + absInt(int(got.G)-int(rest.G)) + absInt(int(got.B)-int(rest.B))
	if diff > 3 {
		t.Fatalf("hovering the active tab changed its surface from %v to %v", rest, got)
	}
}

// The top activity buttons must hover with the same subtle state as the
// bottom rail buttons, while the active button keeps its checked surface.
func TestActivityRailHoverMatchesBottomButtons(t *testing.T) {
	skipIfShort(t)
	_, tt := openTreeApp(t)
	settleMotion(t, tt)
	away := ui.Point{X: 4, Y: 4}
	pixel := func(label string, dx, dy float32) color.RGBA {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s not found; texts=%q", label, tt.Texts())
		}
		if err := tt.Hover(label); err != nil {
			t.Fatal(err)
		}
		settleMotion(t, tt)
		img := tt.Image()
		return color.RGBAModel.Convert(img.At(int(r.X+dx), int(r.Y+dy))).(color.RGBA)
	}
	tt.MoveTo(away)
	settleMotion(t, tt)
	explorer, _ := tt.Find("Explorer")
	rest := color.RGBAModel.Convert(tt.Image().At(int(explorer.X+8), int(explorer.Y+8))).(color.RGBA)
	activeHover := pixel("Explorer", 8, 8)
	if activeHover != rest {
		t.Fatalf("hovering active activity icon changed %v -> %v", rest, activeHover)
	}
	topHover := pixel("Search", 8, 8)
	if topHover == rest {
		t.Fatalf("inactive activity hover did not change the surface (%v)", topHover)
	}
	bottomHover := pixel("Settings", 8, 8)
	if topHover != bottomHover {
		t.Fatalf("top activity hover %v differs from bottom rail hover %v", topHover, bottomHover)
	}
}

// integration: hovering an ON Aa toggle must keep the
// accent fill (Checked merges over Hover), not grey out to the
// OFF-hover shade — the original bug read as "off".
func TestSearchToggleHoverPixel(t *testing.T) {
	skipIfShort(t)
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	_, tt := openGitFixture(t)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	r, ok := tt.Find("Aa")
	if !ok {
		t.Fatalf("Aa toggle not found; texts=%q", tt.Texts())
	}
	px := func() color.RGBA {
		img := tt.Image()
		return color.RGBAModel.Convert(img.At(int(r.X)+3, int(r.Y)+3)).(color.RGBA)
	}
	away := ui.Point{X: 4, Y: 4}

	if err := tt.Hover("Aa"); err != nil {
		t.Fatal(err)
	}
	offHover := px()

	tt.MoveTo(away)
	if err := tt.Click("Aa"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.MoveTo(away)
	tt.Frame()
	onRest := px()

	if err := tt.Hover("Aa"); err != nil {
		t.Fatal(err)
	}
	onHover := px()
	if onHover == offHover {
		t.Fatalf("on-hover painted off-hover color %v (hover greyed the ON toggle)", onHover)
	}
	if onHover != onRest {
		t.Fatalf("on-hover %v differs from on-rest %v; Checked should hold the accent over Hover", onHover, onRest)
	}
}
