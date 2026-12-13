package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Motion rules: animate opacity, pose and scale only, never layout size;
// transitions are declarative (ui.Animate), never per-frame rebuilds;
// reduce-motion lands pose/scale at once while opacity still fades
// (framework-handled); durations stay within 240ms, no springs, exits
// are shorter than enters.

const (
	motionFast = 120 * time.Millisecond
	motionBase = 160 * time.Millisecond
	motionSlow = 200 * time.Millisecond
	motionExit = 100 * time.Millisecond
)

var (
	motionFade = &ui.Transition{
		Animation:    ui.Animation{Duration: motionFast, Ease: ui.EaseOut},
		Opacity:      true,
		ExitDuration: motionExit,
	}
	motionSlide = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: ui.EaseOut},
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
	}
	motionPop = &ui.Transition{
		Animation:    ui.Animation{Duration: motionBase, Ease: ui.EaseOut},
		Opacity:      true,
		Pose:         true,
		ExitDuration: motionExit,
	}
	// motionChevron turns tree chevrons; pose only, no layout change.
	motionChevron = &ui.Transition{
		Animation: ui.Animation{Duration: motionFast, Ease: ui.EaseOut},
		Pose:      true,
	}
)
