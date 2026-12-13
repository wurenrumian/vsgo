package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIFontFamilySchemaAndGetter(t *testing.T) {
	f, ok := fieldOf("uiFontFamily")
	if !ok {
		t.Fatal("uiFontFamily schema row missing")
	}
	if f.Category != settingsCategoryWindow || f.Kind != settingsKindEnum || f.Folder {
		t.Errorf("uiFontFamily schema = %+v, want Window enum Folder=false", f)
	}
	if len(f.Options) == 0 || f.Options[0] != "" {
		t.Errorf("uiFontFamily options = %q..., want first \"\" (System default)", f.Options)
	}
	if got := settingsEnumLabel("uiFontFamily", ""); got != "System default" {
		t.Errorf("uiFontFamily empty label = %q, want System default", got)
	}

	a := New()
	closeAppOnCleanup(t, a)
	if got := a.effectiveUIFontFamily(); got != "" {
		t.Errorf("effectiveUIFontFamily unset = %q, want \"\"", got)
	}
	fam := "Some Sans"
	a.settings.UiFontFamily = &fam
	if got := a.effectiveUIFontFamily(); got != fam {
		t.Errorf("effectiveUIFontFamily = %q, want %q", got, fam)
	}
	blank := "  "
	a.settings.UiFontFamily = &blank
	if got := a.effectiveUIFontFamily(); got != "" {
		t.Errorf("effectiveUIFontFamily blank = %q, want \"\"", got)
	}
}

func TestUIFontFamilyUnknownFallsBackOnLoad(t *testing.T) {
	dir := t.TempDir()
	for _, raw := range []string{
		`{"uiFontFamily":"VSGO No Such Font 9x9"}`,
		`{"uiFontFamily":""}`,
		`{"uiFontFamily":"  "}`,
		`{}`,
	} {
		p := filepath.Join(dir, "settings.json")
		if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadSettings(p).UiFontFamily; got != nil {
			t.Errorf("load %s: UiFontFamily = %q, want nil (system default)", raw, *got)
		}
	}
}

func TestUIFontFamilyThemeFont(t *testing.T) {
	fams := uiFontFamilyNames()
	if len(fams) == 0 {
		t.Skip("no framework font families on this system")
	}
	fam := fams[0]
	p := tempSettingsFile(t)
	if err := saveSettingsFile(p, Settings{UiFontFamily: &fam, SidebarWidth: 264}); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if got := a.viewCtx.Theme().Font; got != fam {
		t.Fatalf("theme Font = %q, want %q from settings", got, fam)
	}
	// Live change back to system default clears th.Font.
	if err := a.setUserPref("uiFontFamily", json.RawMessage(`""`)); err != nil {
		t.Fatalf("setUserPref uiFontFamily: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.viewCtx.Theme().Font; got != "" {
		t.Fatalf("theme Font after clearing = %q, want \"\" (system default)", got)
	}
	if got := a.effectiveUIFontFamily(); got != "" {
		t.Fatalf("effectiveUIFontFamily after clearing = %q, want \"\"", got)
	}
	// Editor font is untouched by the UI family setting.
	if got := a.effectiveFontFamily(); got != monoFallback(a.settings.EditorFontFamily) {
		t.Fatalf("editor font family changed: %q", got)
	}
}
