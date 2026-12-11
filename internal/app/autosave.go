package app

import (
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
)

// autoSaveDelay is the afterDelay idle span; a var so tests can shrink it.
var autoSaveDelay = time.Second

// effectiveAutoSave is the user-level mode (folder settings never override it).
func (a *App) effectiveAutoSave() string {
	switch v := normalizeAutoSave(a.settings.AutoSave); v {
	case "afterDelay", "onFocusChange":
		return v
	default:
		return "off"
	}
}

func (a *App) autoSaveEligible(d *buffers.Doc) bool {
	if d == nil || d.Buffer == nil {
		return false
	}
	if d.External() || d.Untitled() || d.IsImage || d.IsBinary || d.Truncated {
		return false
	}
	if d.State != nil && d.State.ReadOnly {
		return false
	}
	owner := a.bufs
	if a.activeBundle != nil && a.activeBundle.bufs != nil {
		owner = a.activeBundle.bufs
	}
	if owner == nil {
		return true
	}
	cur, ok := owner.Get(d.Rel)
	return ok && cur == d
}

func (a *App) cancelAutoSaveTimer() {
	if a.autoSaveTimer != nil {
		a.autoSaveTimer.Stop()
		a.autoSaveTimer = nil
	}
	a.autoSaveDoc = nil
	a.autoSaveRel = ""
	a.autoSaveVer = 0
	a.autoSaveBundle = nil
}

func (a *App) cancelAutoSaveFor(rel string) {
	if rel != "" && a.autoSaveRel == rel {
		a.cancelAutoSaveTimer()
	}
}

// noteAutoSaveInput schedules an idle save. OnInput runs before the edit
// lands, so the captured version is pre-edit; the fire-time check is
// therefore "version changed since scheduling", which also ignores
// navigation-only keystrokes on a clean buffer.
func (a *App) noteAutoSaveInput(d *buffers.Doc) {
	if a.effectiveAutoSave() != "afterDelay" || !a.autoSaveEligible(d) {
		return
	}
	ver := d.Buffer.Version()
	rel := d.Rel
	bundle := a.activeBundle
	a.cancelAutoSaveTimer()
	a.autoSaveDoc = d
	a.autoSaveRel = rel
	a.autoSaveVer = ver
	a.autoSaveBundle = bundle
	a.autoSaveTimer = bg.AfterFunc(autoSaveDelay, func() {
		a.postRun(func() {
			if a.autoSaveDoc != d || a.autoSaveRel != rel || a.autoSaveBundle != bundle {
				return
			}
			a.cancelAutoSaveTimer()
			if a.effectiveAutoSave() != "afterDelay" || !a.bundleIsActive(bundle) {
				return
			}
			if !a.autoSaveEligible(d) || !d.Buffer.Modified() || d.Buffer.Version() == ver {
				return
			}
			// One-shot: a failed save (conflict cancel, read-only) never retries.
			a.saveDocMode(d, false)
		})
	})
}

// saveOnFocusChange saves prev when the active tab/pane is about to change.
// Window blur has no reliable hook yet, so it never auto-saves.
func (a *App) saveOnFocusChange(prev *buffers.Doc) {
	if a.effectiveAutoSave() != "onFocusChange" || prev == nil {
		return
	}
	if prev.Buffer == nil || !prev.Buffer.Modified() || !a.autoSaveEligible(prev) {
		return
	}
	a.saveDocMode(prev, false)
}
