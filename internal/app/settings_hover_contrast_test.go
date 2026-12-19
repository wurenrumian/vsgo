package app

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

func colorDist(a, b color.RGBA) int {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(a.R)-int(b.R)) + abs(int(a.G)-int(b.G)) + abs(int(a.B)-int(b.B))
}

func saveTestPNG(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if os.Getenv("VSGO_VERIFY_SHOTS") == "" {
		return
	}
	dir := filepath.Join("..", "..", "tmp", "outputs", "2026-12-19-verify")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsRowHoverContrastWithControls(t *testing.T) {
	for _, mode := range []string{"dark", "light"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
			a := New()
			closeAppOnCleanup(t, a)
			a.settings.ThemeMode = mode
			a.settingsOpen.Set(true)
			a.panelState().cat.Set(settingsCategoryEditor)
			tt := ui.NewTester(a.View, 1100, 760)
			if mode == "dark" {
				tt.SetDark(true)
			} else {
				tt.SetDark(false)
			}
			tt.Advance(250 * time.Millisecond)

			decRect, ok := tt.Find("Sticky Scroll Depth decrease")
			if !ok {
				t.Fatalf("stepper button not found; texts=%v", tt.Texts())
			}
			// Hover left of the stepper inside the same settings row.
			hoverPt := ui.Point{X: decRect.X - 80, Y: decRect.Y + decRect.H/2}
			tt.MoveTo(hoverPt)
			tt.Advance(200 * time.Millisecond)

			img := tt.Image()
			rowPx := img.RGBAAt(int(decRect.X-30), int(decRect.Y+decRect.H/2))
			ctrlPx := img.RGBAAt(int(decRect.X+4), int(decRect.Y+4))
			if d := colorDist(rowPx, ctrlPx); d < 30 {
				t.Fatalf("%s: hovered row (%v) and stepper control (%v) too close (dist=%d, want >=30)",
					mode, rowPx, ctrlPx, d)
			}
			saveTestPNG(t, tt, "settings-hover-"+mode+".png")
		})
	}
}

func TestSettingsThemeRowDoesNotOverflowHoverBounds(t *testing.T) {
	t.Setenv("VSGO_SETTINGS", filepath.Join(t.TempDir(), "settings.json"))
	a := New()
	closeAppOnCleanup(t, a)
	// Force modified themeMode so the Reset button sits beside the segmented control.
	a.settings.ThemeMode = "light"
	a.settingsOpen.Set(true)
	a.panelState().cat.Set(settingsCategoryAppearance)
	tt := ui.NewTester(a.View, 1100, 760)
	tt.SetDark(false)
	tt.Advance(250 * time.Millisecond)

	lightBtn, ok := tt.Find(locales.SettingsThemeLight())
	if !ok {
		t.Fatalf("theme light button not found; texts=%v", tt.Texts())
	}
	resetBtn, ok := tt.Find(settingsRowTitle("themeMode") + " reset")
	if !ok {
		t.Fatalf("themeMode reset button not found; texts=%v", tt.Texts())
	}
	hoverPt := ui.Point{X: resetBtn.X - 40, Y: resetBtn.Y + resetBtn.H/2}
	tt.MoveTo(hoverPt)
	tt.Advance(200 * time.Millisecond)

	// Check both the hover-background containment AND right-edge alignment with the row below.
	// The segmented control track extends 2px right of the last button.
	trackRightX := int(lightBtn.X + lightBtn.W + 2)
	rowY := int(lightBtn.Y + lightBtn.H/2)
	img := tt.Image()
	rowBG := img.RGBAAt(int(resetBtn.X-30), rowY)
	outsideTrack := img.RGBAAt(trackRightX+3, rowY)
	saveTestPNG(t, tt, "settings-theme-row-light.png")

	if closeBtn, ok := tt.Find("Close Settings"); ok {
		if float32(trackRightX) > closeBtn.X+closeBtn.W {
			t.Fatalf("theme segmented control track right (%d) exceeds close button right (%.1f)",
				trackRightX, closeBtn.X+closeBtn.W)
		}
	}
	if colorDist(outsideTrack, rowBG) > 6 {
		t.Fatalf("theme segmented control overflows hovered row background (trackRightX=%d rowBG=%v outsideTrack=%v)",
			trackRightX, rowBG, outsideTrack)
	}
}
