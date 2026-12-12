package app

import (
	"github.com/egoist/mygo"

	isettings "vsgo/internal/settings"
)

// Catalogs live in internal/locales (en source, zh-Hans); the
// generated accessors there say messages in the framework locale.

// setAppLocale forwards a normalized tag to the framework; replaced
// in tests so they never touch the real application singleton.
var setAppLocale = func(tag string) {
	if mygo.App.IsReady() {
		mygo.App.SetLocale(tag)
	}
}

func normalizeLocale(v string) string { return isettings.NormalizeLocale(v) }

// applyLocale pushes the current Locale pref (unknown values fall
// back to "") to the framework. The command registry caches
// localized titles, so it is dropped first: a redraw triggered by
// SetLocale then rebuilds titles in the new language.
func (a *App) applyLocale() {
	a.cmdCache = nil
	setAppLocale(normalizeLocale(a.settings.Locale))
}

// ApplyLocaleNow applies the loaded Locale once the framework is
// ready; main calls it from WhenReady before creating windows.
func (a *App) ApplyLocaleNow() { a.applyLocale() }
