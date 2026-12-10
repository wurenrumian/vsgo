package app

import (
	"path"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

// Remote folder browser (remote_open.go): pick another folder on
// the SAME remote host from inside a remote session, instead of
// the local dialog openFolder used to force (silently leaving the
// remote context). It rides the LIVE project transport — unlike
// the SSH panel's pre-connection browser (sshBrowse*), which
// dials a temporary connection just to list — so no extra dial
// happens until the user confirms, and confirming redials with
// the new root (switchRemoteFolder in app.go).
//
// Scope honesty: listing is clamped to the current project root.
// Folders at or above the root's parent are NOT browsable here;
// the absolute-path input is the way to reach them.

// cleanRemoteBrowseRel clamps a browser-relative path to the
// project root: transport.CleanRel already rejects absolute
// paths and any ".." escaping the root, and any rejection falls
// back to "." (the root) instead of escaping.
func cleanRemoteBrowseRel(rel string) string {
	cleaned, err := transport.CleanRel(rel)
	if err != nil {
		return "."
	}
	return cleaned
}

// showRemoteFolderBrowser opens the browser at the current
// project root over the live transport.
//
// Two-step semantics when disconnected: the listing would fail
// over a dead transport, so no browser opens — instead a toast
// explains and the existing remoteReconnect runs. On success the
// user clicks Open Folder again to browse; the reconnect callback
// deliberately does not chain into the browser (redialRemote's
// success toast is the cue).
func (a *App) showRemoteFolderBrowser() {
	if a.remoteHost == nil || a.remoteHost.Peek() == "" {
		return
	}
	if a.remoteState.Peek() != remoteStateConnected {
		a.toastMsg("Remote session is not connected; reconnecting first — open the folder browser again once reconnected.")
		a.remoteReconnect()
		return
	}
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg("open remote folder: no remote project is open")
		return
	}
	a.remoteBrowseGen++
	a.remoteBrowsePath.Set(".")
	a.remoteBrowseAbs.Set("")
	a.remoteBrowseErr.Set("")
	a.remoteBrowseEntries.Set(nil)
	a.remoteBrowseOpen.Set(true)
	a.loadRemoteBrowseDir(".")
}

// closeRemoteFolderBrowser hides the browser and drops any
// in-flight listing. It must NOT close the transport: the browser
// rides the live project transport, which outlives it.
func (a *App) closeRemoteFolderBrowser() {
	if a.remoteBrowseOpen == nil {
		return
	}
	a.remoteBrowseGen++
	a.remoteBrowseOpen.Set(false)
	a.remoteBrowseEntries.Set(nil)
	a.remoteBrowseErr.Set("")
	a.remoteBrowseLoading.Set(false)
	a.remoteBrowsePath.Set(".")
	a.remoteBrowseAbs.Set("")
}

// loadRemoteBrowseDir lists rel (relative to the current project
// root) off the UI thread and publishes only directories. Errors
// land inline (remoteBrowseErr), never as a toast storm.
func (a *App) loadRemoteBrowseDir(rel string) {
	if a.proj == nil || a.proj.T == nil {
		return
	}
	t := a.proj.T
	rel = cleanRemoteBrowseRel(rel)
	a.remoteBrowseGen++
	gen := a.remoteBrowseGen
	a.remoteBrowsePath.Set(rel)
	a.remoteBrowseErr.Set("")
	a.remoteBrowseLoading.Set(true)
	a.remoteBrowseEntries.Set(nil)
	bg.Go(func() {
		entries, err := t.List(rel)
		a.postRun(func() {
			if gen != a.remoteBrowseGen {
				return
			}
			a.remoteBrowseLoading.Set(false)
			if err != nil {
				a.remoteBrowseErr.Set(err.Error())
				return
			}
			var dirs []transport.DirEntry
			for _, e := range entries {
				if e.IsDir {
					dirs = append(dirs, e)
				}
			}
			sortBrowseDirs(dirs)
			a.remoteBrowseEntries.Set(dirs)
		})
	})
}

// navigateRemoteBrowser moves within the current project root;
// the caller resolves ".." via path.Dir, and cleanRemoteBrowseRel
// clamps again at load time (double insurance against escape).
func (a *App) navigateRemoteBrowser(rel string) {
	a.loadRemoteBrowseDir(rel)
}

// sortBrowseDirs orders browser entries visible-first (so a
// home root leads with real folders, not dotdirs), then
// alphabetical within each group (case-insensitive).
func sortBrowseDirs(dirs []transport.DirEntry) {
	sort.SliceStable(dirs, func(i, j int) bool {
		hi := strings.HasPrefix(dirs[i].Name, ".")
		hj := strings.HasPrefix(dirs[j].Name, ".")
		if hi != hj {
			return !hi // non-hidden first
		}
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
}

// browseDirRow is one directory entry in the remote folder
// browsers (remote-open and the SSH panel's pre-connection
// browser): a 28px row with the folder icon, name and a
// trailing chevron when it navigates deeper. The label stays
// a real text node; the caller passes the tester/a11y name.
func (a *App) browseDirRow(iconRel, name, label string, chevron bool, onClick func()) {
	el := ui.Button("").Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 10), s.Radius(9), s.BorderWidth(0),
		s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Justify(s.Start),
		s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)))
	el.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			a.folderIcon(iconRel)
			ui.Text(name).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
			ui.Box().Style(s.Grow(1))
			if chevron {
				ui.Text("›").Style(s.FontSize(14), s.TextColor(colChromeMuted))
			}
		})
	})
	el.Label(label).FocusRing(false).OnClick(onClick)
}

// confirmRemoteFolderBrowser applies the selection: a non-empty
// absolute-path input wins over the browsed relative path.
func (a *App) confirmRemoteFolderBrowser() {
	if abs := strings.TrimSpace(a.remoteBrowseAbs.Peek()); abs != "" {
		a.switchRemoteFolder(abs)
		return
	}
	a.switchRemoteFolder(a.remoteBrowsePath.Peek())
}

// remoteFolderBrowserView is the floating card (sshPanel/picker
// pattern: absolute, ZIndex 50, radiusCard): path line, directory
// rows in the ssh-browser style, an absolute-path override, and
// the Open/Cancel actions.
func (a *App) remoteFolderBrowserView() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(50),
		s.Padding(14, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(500), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusCard), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).OverlayShortcut(0, ui.KeyEscape, func() { a.closeRemoteFolderBrowser() }).Children(func() {
			ui.Text("Open Remote Folder").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			// Root displays as "." (project-relative by design);
			// the absolute root is the transport's RootAbs.
			ui.Text(func() string {
				if p := a.remoteBrowsePath.Get(); p != "." {
					return "Folder: " + p
				}
				return "Folder: . (current project root)"
			}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.Text("Folders under the current project root. For a folder elsewhere on this host, type its absolute path below.").Style(mutedText)
			ui.Show(func() bool { return a.remoteBrowseLoading.Get() }, func() {
				ui.Text("Loading…").Style(mutedText)
			})
			ui.Show(func() bool { return a.remoteBrowseErr.Get() != "" }, func() {
				ui.Text(a.remoteBrowseErr).Style(s.FontSize(12), s.TextColor(colError))
			})
			// Dynamic: entries/path change long after first build.
			ui.ScrollView().Style(s.Height(240), s.Width(s.Fill)).Children(func() {
				ui.Dynamic(func() {
					// No ".." at the root: the root IS the current
					// project (parent dirs via absolute path only).
					ui.Show(func() bool { return a.remoteBrowsePath.Get() != "." }, func() {
						cur := cleanRemoteBrowseRel(a.remoteBrowsePath.Peek())
						a.browseDirRow(path.Dir(cur), "..", "remoteUp", false, func() {
							a.navigateRemoteBrowser(path.Dir(cur))
						})
					})
					for _, e := range a.remoteBrowseEntries.Get() {
						e := e
						cur := cleanRemoteBrowseRel(a.remoteBrowsePath.Peek())
						rel := e.Name
						if cur != "." {
							rel = path.Join(cur, e.Name)
						}
						a.browseDirRow(rel, e.Name, "remoteDir:"+rel, true, func() {
							a.navigateRemoteBrowser(rel)
						})
					}
					ui.Show(func() bool {
						return !a.remoteBrowseLoading.Get() && a.remoteBrowseErr.Get() == "" && len(a.remoteBrowseEntries.Get()) == 0
					}, func() {
						ui.Text("No subfolders here.").Style(mutedText)
					})
				})
			})
			input := ui.TextInput(a.remoteBrowseAbs)
			input.Placeholder("Absolute remote path (optional, e.g. /home/you/other-project)")
			input.OnSubmit(func() { a.confirmRemoteFolderBrowser() })
			input.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape {
					a.closeRemoteFolderBrowser()
					return true
				}
				return false
			})
			input.Style(s.Width(460), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton(func() string {
					if a.remoteState.Get() == remoteStateConnected {
						return "Open This Folder"
					}
					return "Reconnect"
				}).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() {
					if a.remoteState.Peek() == remoteStateConnected {
						a.confirmRemoteFolderBrowser()
						return
					}
					a.closeRemoteFolderBrowser()
					a.remoteReconnect()
				})
				ui.Button("Cancel").Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeRemoteFolderBrowser() })
			})
		})
	})
}
