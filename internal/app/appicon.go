package app

import (
	"embed"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// appicon.png is a byte copy of the default app icon
const defaultAppIconID = "a3"

//go:embed appicon.png
var appIconPNG []byte

//go:embed appicons/*.png
var appIconFS embed.FS

// appIconCandidate is one selectable icon: a stable ID persisted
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
func (a *App) effectiveAppIcon() string {
	return normalizeAppIcon(a.settings.AppIcon)
}

// appIconSignal is this App's brand signal: the current icon ID so
func (a *App) appIconSignal() *ui.Signal[string] {
	if a.appIconSig == nil {
		a.appIconSig = ui.NewSignal(a.effectiveAppIcon())
	}
	return a.appIconSig
}

// appIconSource is the current icon as a brand image source.
func (a *App) appIconSource() ui.ImageSource {
	return decodedAppIcon(a.appIconSignal().Get())
}

// appIconSourcePeek is the untracked twin for build-time branch
func (a *App) appIconSourcePeek() ui.ImageSource {
	return decodedAppIcon(a.appIconSignal().Peek())
}

// applyAppIconToWindows pushes PNG bytes to every live window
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
func (a *App) applyAppIcon() {
	id := a.effectiveAppIcon()
	if sig := a.appIconSignal(); sig.Peek() != id {
		sig.Set(id)
	}
	applyAppIconToWindows(appIconBytes(id))
}
