package app

import (
	"embed"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// appicon.png is a byte copy of the default app icon
// (resources/icon.png, candidate A3): go:embed cannot reach
// outside the package directory, so the copy lives beside this
// file. It is only shown at the app's own brand spots (title bar,
// welcome page) — never on a user project row, whose icon belongs
// to the user's project (user instruction 2026-12-10). Keep the
// two in sync when the default icon changes.
//
// The user-selectable candidates (T-0031) live in appicons/ beside
// this file for the same embed reason; the canonical copies are
// assets/icon-candidates/ in the repo root (A3's canonical repo
// copy is the 512px a3-slate.png there, while the embedded default
// stays the byte-identical 1024px resources/icon.png copy above,
// so the out-of-the-box brand is unchanged byte for byte). The
// steel-blue-code.svg source is not embedded: the framework icon
// APIs take PNG bytes only, so its PNG is the selectable form.
const defaultAppIconID = "a3"

//go:embed appicon.png
var appIconPNG []byte

//go:embed appicons/*.png
var appIconFS embed.FS

// appIconCandidate is one selectable icon: a stable ID persisted
// in settings (never a file path) plus its embedded file. File ""
// means the default bytes in appIconPNG.
type appIconCandidate struct {
	ID   string
	File string
}

var appIconCandidates = []appIconCandidate{
	{ID: "a1", File: "appicons/a1-cyan.png"},
	{ID: "a2", File: "appicons/a2-navy-orange.png"},
	{ID: defaultAppIconID, File: ""},
	{ID: "a4", File: "appicons/a4-navy-cyan.png"},
	{ID: "a5", File: "appicons/a5-teal.png"},
	{ID: "b1", File: "appicons/b1-black.png"},
	{ID: "b2", File: "appicons/b2-navy-code.png"},
	{ID: "b3", File: "appicons/b3-goggles-orange.png"},
	{ID: "b4", File: "appicons/b4-black-cyan.png"},
	{ID: "b5", File: "appicons/b5-crosshair.png"},
	{ID: "steel-blue-code", File: "appicons/steel-blue-code.png"},
}

// appIconIDs returns the candidate IDs in schema/options order.
func appIconIDs() []string {
	ids := make([]string, len(appIconCandidates))
	for i, c := range appIconCandidates {
		ids[i] = c.ID
	}
	return ids
}

func validAppIcon(id string) bool {
	for _, c := range appIconCandidates {
		if c.ID == id {
			return true
		}
	}
	return false
}

// normalizeAppIcon maps an unknown/empty ID to the default (A3):
// the stored representation of "unset" is the default ID itself.
func normalizeAppIcon(id string) string {
	if validAppIcon(id) {
		return id
	}
	return defaultAppIconID
}

// appIconBytes returns the PNG bytes for a candidate ID (unknown
// IDs resolve to the default); nil only if an embedded file is
// unreadable, which the embed guarantees against.
func appIconBytes(id string) []byte {
	id = normalizeAppIcon(id)
	for _, c := range appIconCandidates {
		if c.ID != id {
			continue
		}
		if c.File == "" {
			return appIconPNG
		}
		b, err := appIconFS.ReadFile(c.File)
		if err != nil {
			return nil
		}
		return b
	}
	return appIconPNG
}

var appIconDecoded sync.Map // ID string -> ui.ImageSource (decode successes only)

// decodedAppIcon decodes (once per candidate) the embedded icon
// for in-app brand spots; nil if the framework cannot decode it.
func decodedAppIcon(id string) ui.ImageSource {
	id = normalizeAppIcon(id)
	if v, ok := appIconDecoded.Load(id); ok {
		return v.(ui.ImageSource)
	}
	src, err := ui.DecodeImage(appIconBytes(id))
	if err != nil {
		return nil
	}
	appIconDecoded.Store(id, src)
	return src
}

// effectiveAppIcon is the icon in force: user-level only (no
// folder override — the window icon is application appearance,
// like themeMode's user value but without a folder variant).
func (a *App) effectiveAppIcon() string {
	return normalizeAppIcon(a.settings.AppIcon)
}

// appIconSignals is the per-App brand signal registry (the
// settings-panel registry pattern): the current icon ID as a
// signal so title bar / welcome rebuild when it changes, without
// growing the App struct.
var appIconSignals sync.Map // *App -> *ui.Signal[string]

func (a *App) appIconSignal() *ui.Signal[string] {
	if v, ok := appIconSignals.Load(a); ok {
		return v.(*ui.Signal[string])
	}
	sig := ui.NewSignal(a.effectiveAppIcon())
	actual, _ := appIconSignals.LoadOrStore(a, sig)
	return actual.(*ui.Signal[string])
}

// appIconSource is the current icon as a brand image source.
// Reading the signal inside makes build/Dynamic contexts track it.
func (a *App) appIconSource() ui.ImageSource {
	return decodedAppIcon(a.appIconSignal().Get())
}

// appIconSourcePeek is the untracked twin for build-time branch
// checks (image vs text fallback): the branch never flips for
// our always-decodable embeds, while the tracked closure inside
// ui.Image still re-reads on change. A raw Get at build top level
// trips the framework's untracked-reads test gate.
func (a *App) appIconSourcePeek() ui.ImageSource {
	return decodedAppIcon(a.appIconSignal().Peek())
}

// applyAppIconToWindows pushes PNG bytes to every live window
// icon plus the platform app/Dock icon. Runtime-capable in mygo
// (Window.SetIcon / App.Dock.SetIcon, PNG bytes in, no rebuild):
// Windows sets WM_SETICON title/taskbar sizes, macOS windows show
// no own icon so the Dock image carries it, Linux applies
// _NET_WM_ICON on X11. The installed executable/desktop-entry
// icon is build-time resources and does not change. The IsReady
// guard keeps ui.Tester builds (no App.Run) off the native calls.
// Tests swap this seam to observe application.
var applyAppIconToWindows = func(png []byte) {
	if len(png) == 0 || !mygo.App.IsReady() {
		return
	}
	_ = mygo.App.Dock.SetIcon(png)
	for _, w := range mygo.Windows() {
		_ = w.SetIcon(png)
	}
}

// applyAppIcon makes the effective icon live: brand spots via the
// signal, native windows via applyAppIconToWindows. Called on
// startup (View), on pref writes and on external settings reload.
func (a *App) applyAppIcon() {
	id := a.effectiveAppIcon()
	if sig := a.appIconSignal(); sig.Peek() != id {
		sig.Set(id)
	}
	applyAppIconToWindows(appIconBytes(id))
}
