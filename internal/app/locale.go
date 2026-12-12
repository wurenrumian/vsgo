package app

import (
	"github.com/egoist/mygo"

	isettings "vsgo/internal/settings"
)

// Locale catalogs land in a later batch at internal/locales/en.json
// and internal/locales/zh-Hans.json; this file only carries the
// setting to the framework seam. No catalog files exist yet.

// setAppLocale forwards a normalized tag to the framework; replaced
// in tests so they never touch the real application singleton.
var setAppLocale = func(tag string) {
	if mygo.App.IsReady() {
		mygo.App.SetLocale(tag)
	}
}

func normalizeLocale(v string) string { return isettings.NormalizeLocale(v) }

// applyLocale pushes the current Locale pref (unknown values fall
// back to "") to the framework.
func (a *App) applyLocale() {
	setAppLocale(normalizeLocale(a.settings.Locale))
}

// ApplyLocaleNow applies the loaded Locale once the framework is
// ready; main calls it from WhenReady before creating windows.
func (a *App) ApplyLocaleNow() { a.applyLocale() }
