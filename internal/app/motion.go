package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Motion system: declarative paint-thread transitions (ui.Animate, Match,
// ContentTransition, s.Collapse) calibrated for crisp editor feel. Springs
// preserve velocity on rapid interruption; curves use EaseOut/CubicBezier with
// exits faster than enters. Reduce-motion is handled natively by MyGo (pose,
// position and collapse snap while colors and opacity still fade).

const (
	motionMicroDur = 100 * time.Millisecond
	motionFast     = 120 * time.Millisecond
	motionBase     = 160 * time.Millisecond
	motionSlow     = 220 * time.Millisecond
	motionExit     = 110 * time.Millisecond
	motionScroll   = 130 * time.Millisecond
)

var (
	// Standard ease-out curve with snappy start and silk landing (Winc-calibrated).
	motionEaseOut = ui.CubicBezier(0.16, 1, 0.3, 1)
	motionEaseIn  = ui.CubicBezier(0.4, 0, 1, 1)

	// Perceptual springs (short period, subtle or zero overshoot, settle <350ms).
	motionSpringSnappy = ui.Animation{
		Spring: ui.SpringOptions{Duration: 210 * time.Millisecond, Bounce: 0.05},
	}
	motionSpringGentle = ui.Animation{
		Spring: ui.SpringOptions{Duration: 230 * time.Millisecond, Bounce: 0},
	}

	// motionMicro smoothly interpolates interactive hover/pressed/checked colors
	// in Oklab space on buttons, tabs, rows, and focus rings without bindings.
	motionMicro = &ui.Transition{
		Animation: ui.Animation{Duration: motionMicroDur, Ease: ui.EaseOut, Oklab: true},
		Colors:    true,
	}

	// motionTheme crossfades workbench chrome surfaces on light/dark theme switches.
	motionTheme = &ui.Transition{
		Animation: ui.Animation{Duration: motionSlow, Ease: ui.EaseOut, Oklab: true},
		Colors:    true,
		Shadow:    true,
	}

	// motionFade fades overlays, backdrops, and subtle view switches.
	motionFade = &ui.Transition{
		Animation:    ui.Animation{Duration: motionFast, Ease: ui.EaseOut},
		Opacity:      true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionBackdrop dims behind modal dialogs (Settings, Keybindings, SSH, etc.).
	motionBackdrop = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: ui.EaseOut},
		Opacity:      true,
		ExitDuration: motionExit,
	}

	// motionSlide glides floating bars, side panels, and sticky/view switches.
	motionSlide = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: motionEaseOut},
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionPop springs compact popups, find bars, and inline cards into view.
	motionPop = &ui.Transition{
		Animation:    motionSpringSnappy,
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionDialog scales and fades modal cards (0.96->1.0 enter, 1.0->0.98 exit).
	motionDialog = &ui.Transition{
		Animation:    ui.Animation{Duration: motionSlow, Ease: motionEaseOut},
		Opacity:      true,
		Pose:         true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     motionEaseIn,
	}

	// motionCollapse smoothly reveals/hides panels along their parent flex axis
	// (horizontal for sidebar, vertical for bottom panel / branch drawer / banners).
	motionCollapse = &ui.Transition{
		Animation:    ui.Animation{Duration: motionSlow, Ease: motionEaseOut},
		Opacity:      true,
		Pose:         true,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     motionEaseIn,
	}

	// motionCollapseFast is a brisk accordion for inline strips (replace row, branch drawer, banners).
	motionCollapseFast = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: motionEaseOut},
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionChevron rotates tree and section chevrons with a crisp spring.
	motionChevron = &ui.Transition{
		Animation: motionSpringSnappy,
		Pose:      true,
	}

	// motionScrollAnim glides ScrollView / ScrollIntoView programmatic scrolls.
	motionScrollAnim = ui.Animation{Duration: motionScroll, Ease: motionEaseOut}

	// ContentTransition presets for icon swaps and rolling numeric counters.
	motionContentIcon = ui.ContentTransition{
		Animation: motionSpringSnappy,
	}
	motionContentFade = ui.ContentTransition{
		Animation: ui.Animation{Duration: motionFast, Ease: ui.EaseOut},
	}
	motionContentNumeric = ui.ContentTransition{
		Numeric:   true,
		Animation: ui.Animation{Duration: motionBase, Ease: motionEaseOut},
	}

	// Reusable style bundles for modal cards and interactive micro-transitions.
	styleDialogCardMotion = s.Of(
		ui.Animate(motionDialog),
		s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(8)),
		s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(4)),
	)
	stylePopoverMotion = s.Of(
		ui.Animate(motionPop),
		s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(-6)),
		s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(-4)),
	)
	styleBackdropMotion = s.Of(
		ui.Animate(motionBackdrop),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	styleViewSwitchMotion = s.Of(
		ui.Animate(motionSlide),
		s.Enter(s.Opacity(0), s.Y(4)),
	)
	styleCollapseVertMotion = s.Of(
		ui.Animate(motionCollapseFast),
		s.Enter(s.Collapse(true), s.Opacity(0), s.Y(-4)),
		s.Exit(s.Collapse(true), s.Opacity(0), s.Y(-4)),
	)
)

// Shared-element Match keys for spring-gliding active indicators.
type (
	activityIndicatorMatch  struct{}
	bottomTabIndicatorMatch struct{}
	settingsCatMatch        struct{}
	tabIndicatorMatch       struct{ groupID int }
	gitGraphScopeMatch      struct{}
)

// motionIndicator returns a shared-element Match transition that glides an
// active pill/underline smoothly from its previous position to its new one.
func motionIndicator(key any) *ui.Transition {
	return &ui.Transition{
		Animation: motionSpringGentle,
		Match:     key,
		Colors:    true,
		Opacity:   true,
	}
}
