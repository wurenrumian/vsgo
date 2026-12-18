package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"vsgo/internal/locales"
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
	ind := motionIndicator(activityIndicatorMatch{})
	if ind.Match == nil {
		t.Error("motionIndicator must set Match")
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
	tt.Advance(50 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("closePicker did not clear picker state")
	}
	settleMotion(t, tt)
	if tt.Focused(locales.PickerPlaceholderFiles()) {
		t.Fatal("picker search field kept focus after exit")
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
