package app

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

// paneAction is one optional button under an empty pane's text.
type paneAction struct {
	Label   string
	OnClick func()
}

// loadingPane is the shared in-sidebar loading state: muted text on
// the pane padding, no border or divider (AGENTS.md hard rule 3).
func loadingPane(text string) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6), styleViewSwitchMotion).Role(ui.RoleStatus).Label(text).Children(func() {
		loadingLine(text)
	})
}

// loadingLine pairs a small spinner with a muted status line.
func loadingLine(text string) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Spinner().Style(s.Width(14), s.Height(14))
		ui.Text(text).Style(mutedText, s.SingleLine(true))
	})
}

// emptyPane is the shared no-content state, with optional actions.
func emptyPane(text string, actions ...paneAction) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
		ui.Text(text).Style(mutedText, s.SingleLine(true))
		for _, act := range actions {
			if act.Label == "" || act.OnClick == nil {
				continue
			}
			ui.Button(act.Label).Style(styleBoxButton, s.Height(24), s.Padding(0, 10), s.AlignSelf(s.Start)).
				FocusRing(false).OnClick(act.OnClick)
		}
	})
}

// offlineBanner is one sidebar-width strip for a lost remote
// session; retry (when set) renders the reconnect button.
func offlineBanner(text string, retry func()) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(8), s.Align(s.Center),
		s.Background(colInputBG), s.Radius(radiusControl), ui.Animate(motionTheme), s.Overflow(s.Clip)).Children(func() {
		ui.Text("⚠").Style(s.FontSize(13), s.TextColor(colWarning), s.NoShrink(true))
		ui.Text(text).Style(s.FontSize(12), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).Role(ui.RoleAlert)
		if retry != nil {
			ui.Button(locales.RemoteRetry()).Style(styleBoxButton, s.Height(24), s.Padding(0, 10), s.NoShrink(true)).
				FocusRing(false).Tooltip(locales.RemoteRetryTooltip()).OnClick(retry)
		}
	})
}

// remoteDisconnectedVisible reports the lost-session state the
// sidebar banners react to (reconnecting is left to the editor banner).
func (a *App) remoteDisconnectedVisible() bool {
	if a.remoteHost.Get() == "" {
		return false
	}
	return a.remoteState.Get() == remoteStateDisconnected
}

// sidebarOfflineBanner shows the offline strip with the existing
// reconnect entry point; host is read inside the banner binding.
func (a *App) sidebarOfflineBanner() {
	ui.Show(func() bool { return a.remoteDisconnectedVisible() }, func() {
		host := a.remoteHost.Peek()
		text := locales.RemoteDisconnected()
		if host != "" {
			text = locales.ToastDisconnectedFrom(host)
		}
		offlineBanner(text, func() { a.remoteReconnect() })
	})
}

// latestSearchError is the newest recorded "search: …" failure, or
// "" — rg failures already land in the error center via toast.
func latestSearchError(entries []errorEntry) string {
	for _, entrie := range slices.Backward(entries) {
		if strings.HasPrefix(entrie.Msg, "search:") {
			return entrie.Msg
		}
	}
	return ""
}
