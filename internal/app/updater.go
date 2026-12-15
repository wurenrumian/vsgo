package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
)

// Updater seams: the plugin's package funcs panic while no plugin is
// active (headless tests), so every call goes through a recover guard
// or a test-stubbed var.
var (
	updaterCheckNowFn = func() bool {
		ok := safeUpdaterCall(func() { updater.CheckForUpdates() })
		return ok
	}
	updaterAvailableFn = func() string {
		v := ""
		safeUpdaterCall(func() { v = updater.AvailableVersion() })
		return v
	}
	updaterLastCheckFn = func() time.Time {
		var t time.Time
		safeUpdaterCall(func() { t = updater.LastCheck() })
		return t
	}
	updaterSetChecksFn = func(on bool) {
		safeUpdaterCall(func() { updater.SetAutomaticChecks(on) })
	}
	updaterSetDownloadsFn = func(on bool) {
		safeUpdaterCall(func() { updater.SetAutomaticDownloads(on) })
	}
	updaterAutoChecksFn = func() (bool, bool) {
		v := false
		ok := safeUpdaterCall(func() { v = updater.AutomaticChecks() })
		return v, ok
	}
	updaterAutoDownloadsFn = func() (bool, bool) {
		v := false
		ok := safeUpdaterCall(func() { v = updater.AutomaticDownloads() })
		return v, ok
	}
	updaterOnChangeFn = func(fn func()) func() {
		var off func()
		if safeUpdaterCall(func() { off = updater.OnChange(fn) }) && off != nil {
			return off
		}
		return func() {}
	}
	updaterOnInstalledFn = func(fn func()) func() {
		var off func()
		if safeUpdaterCall(func() { off = updater.OnInstalled(fn) }) && off != nil {
			return off
		}
		return func() {}
	}
	updaterOpenURLFn = func(url string) {
		safeUpdaterCall(func() { _ = mygo.Shell.OpenExternal(url) })
	}
)

func safeUpdaterCall(fn func()) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	fn()
	return true
}

func updaterSetAutomaticChecks(on bool)    { updaterSetChecksFn(on) }
func updaterSetAutomaticDownloads(on bool) { updaterSetDownloadsFn(on) }

const updateCheckTimeout = 30 * time.Second

// SetAppVersion records the running build's version (main passes its
// appVersion); it drives the one-time updated notice.
func (a *App) SetAppVersion(v string) { a.appVersion = strings.TrimSpace(v) }

func (a *App) updateAvailableSig() *ui.Signal[string] {
	if a.updateAvailable == nil {
		a.updateAvailable = ui.NewSignal("")
	}
	return a.updateAvailable
}

func (a *App) updateCheckingSig() *ui.Signal[bool] {
	if a.updateChecking == nil {
		a.updateChecking = ui.NewSignal(false)
	}
	return a.updateChecking
}

func (a *App) updateInstalledSig() *ui.Signal[bool] {
	if a.updateInstalled == nil {
		a.updateInstalled = ui.NewSignal(false)
	}
	return a.updateInstalled
}

// InitUpdater wires the updater plugin to this App: subscriptions plus
// the persisted opt-ins. Idempotent; safe without the plugin.
func (a *App) InitUpdater() { a.initUpdater() }

func (a *App) initUpdater() {
	if a.updaterInit {
		return
	}
	a.updaterInit = true
	offChange := updaterOnChangeFn(func() {
		a.postRun(func() { a.refreshUpdaterUI() })
	})
	a.updaterOffs = append(a.updaterOffs, offChange)
	offInstalled := updaterOnInstalledFn(func() {
		// The notice itself shows on first launch of the new build
		// (consumeUpdateNotice); here we flag the downloaded/ready-to-restart badge.
		a.postRun(func() {
			a.updateInstalledSig().Set(true)
			a.refreshUpdaterUI()
		})
	})
	a.updaterOffs = append(a.updaterOffs, offInstalled)
	updaterSetAutomaticChecks(a.settings.UpdatesAutoCheck)
	updaterSetAutomaticDownloads(a.settings.UpdatesAutoDownload && a.settings.UpdatesAutoCheck)
	a.refreshUpdaterUI()
}

func (a *App) teardownUpdater() {
	if a.updateCheckTimer != nil {
		a.updateCheckTimer.Stop()
		a.updateCheckTimer = nil
	}
	a.updateCheckGen.Bump()
	for _, off := range a.updaterOffs {
		off()
	}
	a.updaterOffs = nil
	a.updaterInit = false
}

func (a *App) refreshUpdaterUI() {
	if a.updateCheckTimer != nil {
		a.updateCheckTimer.Stop()
		a.updateCheckTimer = nil
	}
	avail := updaterAvailableFn()
	a.updateAvailableSig().Set(avail)
	if avail == "" {
		a.updateInstalledSig().Set(false)
	}
	a.updateCheckingSig().Set(false)
	// Sync preference toggles mutated inside the native updater window back to settings.json.
	changed := false
	if ac, ok := updaterAutoChecksFn(); ok && ac != a.settings.UpdatesAutoCheck {
		a.settings.UpdatesAutoCheck = ac
		changed = true
	}
	if ad, ok := updaterAutoDownloadsFn(); ok && ad != a.settings.UpdatesAutoDownload {
		a.settings.UpdatesAutoDownload = ad
		changed = true
	}
	if changed {
		a.saveSettingsSoon()
		if a.settingsOpen != nil && a.settingsOpen.Peek() {
			a.panelSyncSignals()
		}
	}
	if a.settingsOpen != nil && a.settingsOpen.Peek() {
		a.panelBump()
	}
}

// RecordUpdaterError is wired to updater.Options.ErrorDetail (called from the
// updater's check goroutine). It unlocks the Checking state immediately and
// records the error in the Errors panel.
func (a *App) RecordUpdaterError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	a.postRun(func() {
		if a.updateCheckTimer != nil {
			a.updateCheckTimer.Stop()
			a.updateCheckTimer = nil
		}
		a.updateCheckGen.Bump()
		a.updateCheckingSig().Set(false)
		a.recordOpError("updater", "check", time.Now(), err)
		if a.settingsOpen != nil && a.settingsOpen.Peek() {
			a.panelBump()
		}
	})
	return msg
}

// checkForUpdatesNow starts a manual check; the button stays in its
// Checking state until OnChange lands or the timeout clears it.
func (a *App) checkForUpdatesNow() {
	a.initUpdater()
	sig := a.updateCheckingSig()
	if sig.Peek() {
		return
	}
	sig.Set(true)
	if !updaterCheckNowFn() {
		sig.Set(false)
		return
	}
	if a.updateCheckTimer != nil {
		a.updateCheckTimer.Stop()
	}
	tk := a.updateCheckGen.Next()
	a.updateCheckTimer = bg.AfterFunc(updateCheckTimeout, func() {
		a.postRun(func() {
			if !tk.Current() {
				return
			}
			a.updateCheckTimer = nil
			sig.Set(false)
			if a.settingsOpen != nil && a.settingsOpen.Peek() {
				a.panelBump()
			}
		})
	})
}

func formatUpdateVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

func releaseURLForVersion(v string) string {
	return "https://github.com/wurenrumian/vsgo/releases/tag/" + formatUpdateVersion(v)
}

func (a *App) lastCheckedText() string {
	t := updaterLastCheckFn()
	if t.IsZero() {
		return locales.SettingsUpdateLastCheckedNever()
	}
	return locales.SettingsUpdateLastCheckedAt(t.Format("2006-01-02 15:04"))
}

// consumeUpdateNotice shows the one-time updated toast on the first
// launch whose version differs from the persisted last-run version.
func (a *App) consumeUpdateNotice() {
	cur := strings.TrimSpace(a.appVersion)
	if cur == "" {
		return
	}
	if a.updateNoticeDone {
		return
	}
	a.updateNoticeDone = true
	prev := strings.TrimSpace(a.settings.LastRunVersion)
	if prev == cur {
		return
	}
	a.settings.LastRunVersion = cur
	a.saveSettingsSoon()
	if prev == "" {
		return // first launch ever: no update happened
	}
	version := formatUpdateVersion(cur)
	msg := fmt.Sprintf("%s · %s", locales.ToastUpdatedTo(version), locales.ToastWhatsNew())
	// toastWithAction keeps the What's New action; message already
	// carries it as the spec wording, action label stays short.
	a.toastWithAction(msg, locales.ToastWhatsNew(), func() {
		updaterOpenURLFn(releaseURLForVersion(cur))
	})
}
