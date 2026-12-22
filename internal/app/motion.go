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
	tooltipShowDelay = 900 * time.Millisecond
)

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
		Opacity:   true,
	}

	// motionTheme crossfades workbench chrome surfaces on light/dark theme switches.
	motionTheme = &ui.Transition{
		Animation: ui.Animation{Duration: motionSlow, Ease: ui.EaseOut, Oklab: true},
		Colors:    true,
		Shadow:    true,
	}

	// motionFade fades overlays, backdrops, and subtle view switches.
	motionFade = &ui.Transition{
		Animation:    ui.Animation{Duration: motionFast, Ease: ui.EaseOut, Oklab: true},
		Colors:       true,
		Shadow:       true,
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
		Animation:    ui.Animation{Duration: motionBase, Ease: motionEaseOut, Oklab: true},
		Colors:       true,
		Shadow:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionPop springs compact popups, find bars, and inline cards into view.
	motionPop = &ui.Transition{
		Animation:    motionSpringSnappy,
		Colors:       true,
		Shadow:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionDialog scales and fades modal cards (0.96->1.0 enter, 1.0->0.98 exit).
	motionDialog = &ui.Transition{
		Animation:    ui.Animation{Duration: motionSlow, Ease: motionEaseOut, Oklab: true},
		Colors:       true,
		Shadow:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     motionEaseIn,
	}

	// motionCollapse smoothly reveals/hides panels along their parent flex axis
	// (horizontal for sidebar, vertical for bottom panel / branch drawer / banners).
	motionCollapse = &ui.Transition{
		Animation:    ui.Animation{Duration: motionSlow, Ease: motionEaseOut, Oklab: true},
		Colors:       true,
		Shadow:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     motionEaseIn,
	}

	// motionCollapseFast is a brisk accordion for inline strips (replace row, branch drawer, banners).
	motionCollapseFast = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: motionEaseOut, Oklab: true},
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionDialogHeight is motionDialog plus a height track so cards whose
	// content loads or swaps morph instead of jumping. Width stays manual.
	motionDialogHeight = &ui.Transition{
		Animation:    motionDialog.Animation,
		Colors:       true,
		Shadow:       true,
		Opacity:      true,
		Pose:         true,
		Height:       true,
		ExitDuration: motionDialog.ExitDuration,
		ExitEase:     motionDialog.ExitEase,
	}

	// motionMinimap collapses the strip beside the editor, fades it, and
	// crossfades its surface on theme switches.
	motionMinimap = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: ui.EaseOut, Oklab: true},
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     motionEaseIn,
	}

	// motionChevron rotates tree and section chevrons with a crisp spring.
	motionChevron = &ui.Transition{
		Animation: motionSpringSnappy,
		Pose:      true,
	}

	// motionSelected animates a component's own selected state (surface,
	// border, foreground) instead of gliding a separate selection strip.
	motionSelected = &ui.Transition{
		Animation: ui.Animation{Duration: motionBase, Ease: ui.EaseOut, Oklab: true},
		Colors:    true,
	}

	// motionScrollAnim glides ScrollView / ScrollIntoView programmatic scrolls.
	motionScrollAnim  = ui.Animation{Duration: motionScroll, Ease: motionEaseOut}
	motionTooltipFade = ui.Animation{Duration: motionFast, Ease: ui.EaseOut}
	motionListMove    = ui.Animation{Duration: motionBase, Ease: motionEaseOut}
	motionSplitOpen   = ui.Animation{Duration: motionSlow, Ease: ui.EaseOut}
	motionSplitClose  = ui.Animation{Duration: 140 * time.Millisecond, Ease: motionEaseIn}
	motionPaneOpen    = &ui.Transition{
		Animation: ui.Animation{Duration: motionSlow, Ease: ui.EaseOut},
		Opacity:   true,
		Pose:      true,
	}
	// motionPaneContentSwitch fades and lifts the editor body when the file
	// shown inside an existing search-preview pane is replaced.
	motionPaneContentSwitch = &ui.Transition{
		Animation: ui.Animation{Duration: motionSlow, Ease: motionEaseOut},
		Opacity:   true,
		Pose:      true,
	}
	// motionSettingsSwitch refreshes the settings rows when the category,
	// scope, filter or search query changes.
	motionSettingsSwitch = &ui.Transition{
		Animation: ui.Animation{Duration: motionBase, Ease: motionEaseOut},
		Opacity:   true,
		Pose:      true,
	}

	// motionTabChip slides tab chips on add/remove/reorder and fades colors.
	motionTabChip = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: motionEaseOut},
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		Position:     true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionStatusItem gives status-bar items a width collapse plus a soft pop.
	motionStatusItem = &ui.Transition{
		Animation:    motionSpringSnappy,
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

	// motionToast slides toasts into the stack and glides displaced siblings.
	motionToast = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: motionEaseOut},
		Opacity:      true,
		Pose:         true,
		Position:     true,
		ExitDuration: motionExit,
		ExitEase:     motionEaseIn,
	}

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
	styleDialogCardHeightMotion = s.Of(
		ui.Animate(motionDialogHeight),
		s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(8)),
		s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(4)),
	)
	styleMinimapMotion = s.Of(
		ui.Animate(motionMinimap),
		s.Enter(s.Collapse(true), s.Opacity(0)),
		s.Exit(s.Collapse(true), s.Opacity(0)),
	)
	styleModalScrim = s.Of(
		s.Background(s.RGBA(0, 0, 0, 0.22)),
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
	styleTooltipMotion = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    motionTooltipFade,
			Opacity:      true,
			ExitDuration: motionExit,
			ExitEase:     motionEaseIn,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	styleViewSwitchMotion = s.Of(
		ui.Animate(motionSlide),
		s.Enter(s.Opacity(0), s.Y(4)),
	)
	stylePanelFadeMotion = s.Of(
		ui.Animate(motionFade),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	stylePaneContentSwitchMotion = s.Of(
		ui.Animate(motionPaneContentSwitch),
		s.Enter(s.Opacity(0), s.Y(10)),
	)
	styleSettingsSwitchMotion = s.Of(
		ui.Animate(motionSettingsSwitch),
		s.Enter(s.Opacity(0), s.Y(6)),
	)
	styleTreeRowMotion = s.Of(
		ui.Animate(motionCollapseFast),
		s.Enter(s.Collapse(true), s.Opacity(0)),
		s.Exit(s.Collapse(true), s.Opacity(0)),
	)
	styleTreeRowCollapsing = s.Of(
		ui.Animate(motionCollapseFast),
		s.Collapse(true), s.Opacity(0),
	)
	styleTabChipMotion = s.Of(
		ui.Animate(motionTabChip),
		s.Enter(s.Opacity(0), s.Y(2)),
		s.Exit(s.Opacity(0)),
	)
	styleToastMotion = s.Of(
		ui.Animate(motionToast),
		s.Enter(s.Opacity(0), s.Y(8), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Y(4), s.Scale(0.98)),
	)
	styleCollapseVertMotion = s.Of(
		ui.Animate(motionCollapseFast),
		s.Enter(s.Collapse(true), s.Opacity(0), s.Y(-4)),
		s.Exit(s.Collapse(true), s.Opacity(0), s.Y(-4)),
	)
	styleCollapseHorizMotion = s.Of(
		ui.Animate(motionCollapseFast),
		s.Enter(s.Collapse(true), s.Opacity(0)),
		s.Exit(s.Collapse(true), s.Opacity(0)),
	)
)

// styleMenu adds the popover motion to in-window context/dropdown menus
// without changing their themed surface or row styles.
func styleMenu(m *ui.Menu) {
	m.Style(stylePopoverMotion)
}

// motionSnapsNow reports whether the current UI context skips motion,
// for custom frame loops that MyGo's declarative transitions do not cover.
func motionSnapsNow() bool {
	c := ui.Current()
	p := c.Preferences()
	return p.ReduceMotion || c.Instant()
}

// paneEnterMotion fades and nudges a newly split pane in from the side it
// was created on while its share of the split opens.
func paneEnterMotion(dx, dy float32) s.Attr {
	return s.Of(
		ui.Animate(motionPaneOpen),
		s.Enter(s.Opacity(0), s.X(dx), s.Y(dy)),
	)
}
