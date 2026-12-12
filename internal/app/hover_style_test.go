package app

import (
	"image/color"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// T-0043: the settings rail's selected row must not hover to the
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

// T-0043 integration: hovering an ON Aa toggle must keep the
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
