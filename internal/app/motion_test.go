package app

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"vsgo/internal/locales"
)

func TestMotionTokens(t *testing.T) {
	if !(motionFast < motionBase && motionBase < motionSlow) {
		t.Fatalf("token order: fast=%v base=%v slow=%v", motionFast, motionBase, motionSlow)
	}
	if motionSlow > 240*time.Millisecond || motionExit >= motionFast {
		t.Fatalf("slow=%v exit=%v fast=%v", motionSlow, motionExit, motionFast)
	}
	for name, tr := range map[string]*ui.Transition{
		"fade":  motionFade,
		"slide": motionSlide,
		"pop":   motionPop,
	} {
		a := tr.Animation
		if a.Duration <= 0 || a.Duration > 240*time.Millisecond {
			t.Errorf("%s duration = %v, want (0, 240ms]", name, a.Duration)
		}
		if tr.ExitDuration <= 0 || tr.ExitDuration >= a.Duration {
			t.Errorf("%s exit = %v, want shorter than enter %v", name, tr.ExitDuration, a.Duration)
		}
		if a.Ease == nil || math.Abs(float64(a.Ease(0.5)-ui.EaseOut(0.5))) > 1e-6 {
			t.Errorf("%s ease is not EaseOut", name)
		}
		if a.Spring.Duration != 0 || a.Spring.Bounce != 0 || a.Spring.Stiffness != 0 || a.Spring.Damping != 0 {
			t.Errorf("%s uses a spring: %+v", name, a.Spring)
		}
		if !tr.Opacity || tr.Size || tr.Position || tr.Width || tr.Height {
			t.Errorf("%s must animate opacity/pose only, never layout size: %+v", name, *tr)
		}
	}
	if !motionSlide.Pose || !motionPop.Pose {
		t.Error("slide/pop must animate pose")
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
