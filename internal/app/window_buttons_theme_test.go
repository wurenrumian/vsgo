package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The native caption-button theme follows the effective appearance via
// the seam, so no real window is needed: forced light/dark map to
// ThemeLight/ThemeDark, a theme change re-applies, and windows owned
// by this App (workspace entry + editor satellite) are all covered.
func TestWindowButtonsThemeFollowsEffectiveDark(t *testing.T) {
	type call struct {
		win *mygo.Window
		src mygo.ThemeSource
	}
	var calls []call
	prev := setWindowButtonsTheme
	setWindowButtonsTheme = func(w *mygo.Window, src mygo.ThemeSource) {
		calls = append(calls, call{w, src})
	}
	t.Cleanup(func() { setWindowButtonsTheme = prev })

	a := New()
	closeAppOnCleanup(t, a)
	o := newWindowOrchestrator()
	a.orchestrator = o
	win := &mygo.Window{}
	e := o.ensureRegistered(a)
	e.win = win
	ewWin := &mygo.Window{}
	o.editorWindows = append(o.editorWindows, &editorWindow{owner: a, win: ewWin})

	// Forced light: both windows get ThemeLight. viewCtx is nil here,
	// so applyThemeNow exercises the direct sync path.
	a.themeMode.Set("light")
	a.applyThemeNow()
	if len(calls) != 2 {
		t.Fatalf("light sync calls = %v, want workspace + editor window", calls)
	}
	for _, c := range calls {
		if c.src != mygo.ThemeLight {
			t.Fatalf("light theme sent %q, want ThemeLight", c.src)
		}
	}
	if calls[0].win != win || calls[1].win != ewWin {
		t.Fatalf("sync window order = %p,%p want workspace,editor", calls[0].win, calls[1].win)
	}

	// Theme change re-applies with the new appearance.
	calls = nil
	a.themeMode.Set("dark")
	a.applyThemeNow()
	if len(calls) != 2 {
		t.Fatalf("dark sync calls = %v, want 2", calls)
	}
	for _, c := range calls {
		if c.src != mygo.ThemeDark {
			t.Fatalf("dark theme sent %q, want ThemeDark", c.src)
		}
	}

	// Source mapping is the whole selection rule.
	if windowButtonsThemeSource(true) != mygo.ThemeDark || windowButtonsThemeSource(false) != mygo.ThemeLight {
		t.Fatal("windowButtonsThemeSource mapping wrong")
	}
}

// Follow-system mode: when the OS flips appearance, the resolved window
// theme change re-syncs the caption buttons without a manual theme action.
func TestWindowButtonsThemeFollowsSystemAppearance(t *testing.T) {
	prev := setWindowButtonsTheme
	var calls []mygo.ThemeSource
	setWindowButtonsTheme = func(w *mygo.Window, src mygo.ThemeSource) {
		calls = append(calls, src)
	}
	t.Cleanup(func() { setWindowButtonsTheme = prev })

	a := New()
	closeAppOnCleanup(t, a)
	a.themeMode.Set("system")
	o := newWindowOrchestrator()
	a.orchestrator = o
	e := o.ensureRegistered(a)
	e.win = &mygo.Window{}
	tt := ui.NewTester(a.View, 800, 600)
	defer tt.Close()
	tt.Advance(50 * time.Millisecond)
	calls = nil

	tt.SetDark(true)
	tt.Advance(100 * time.Millisecond)
	if len(calls) == 0 || calls[len(calls)-1] != mygo.ThemeDark {
		t.Fatalf("system dark sync calls = %v, want ThemeDark", calls)
	}
	calls = nil
	tt.SetDark(false)
	tt.Advance(100 * time.Millisecond)
	if len(calls) == 0 || calls[len(calls)-1] != mygo.ThemeLight {
		t.Fatalf("system light sync calls = %v, want ThemeLight", calls)
	}
}

// No window, no orchestrator, and nil editor records must not panic
// (headless ui.Tester runs and bare Apps rely on this).
func TestWindowButtonsThemeNilSafe(t *testing.T) {
	prev := setWindowButtonsTheme
	setWindowButtonsTheme = func(w *mygo.Window, src mygo.ThemeSource) {
		t.Errorf("seam called for nil window (%v, %q)", w, src)
	}
	t.Cleanup(func() { setWindowButtonsTheme = prev })

	bare := New()
	closeAppOnCleanup(t, bare)
	bare.themeMode.Set("dark")
	bare.applyThemeNow() // orchestrator present from New, no entry win
	bare.applyWindowButtonsTheme(nil)
	bare.syncWindowButtonsTheme()

	o := newWindowOrchestrator()
	bare.orchestrator = o
	o.editorWindows = append(o.editorWindows, nil, &editorWindow{owner: bare})
	bare.syncWindowButtonsTheme()

	// A nil App receiver on the sync path is guarded too.
	var nilApp *App
	nilApp.syncWindowButtonsTheme()
}
