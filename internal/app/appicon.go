package app

import (
	"sync"

	_ "embed"

	"github.com/egoist/mygo/ui"
)

// appicon.png is a byte copy of the default app icon
// (resources/icon.png, candidate A3): go:embed cannot reach
// outside the package directory, so the copy lives beside this
// file. It is only shown at the app's own brand spots (title bar,
// welcome page) — never on a user project row, whose icon belongs
// to the user's project (user instruction 2026-12-10). Keep the
// two in sync when the default icon changes (T-0031 may later
// make the icon user-selectable).
//
//go:embed appicon.png
var appIconPNG []byte

var (
	appIconOnce sync.Once
	appIconSrc  ui.ImageSource
)

// appIconSource decodes the embedded default icon once; nil if
// the framework cannot decode it (callers then omit the image).
func appIconSource() ui.ImageSource {
	appIconOnce.Do(func() { appIconSrc, _ = ui.DecodeImage(appIconPNG) })
	return appIconSrc
}
