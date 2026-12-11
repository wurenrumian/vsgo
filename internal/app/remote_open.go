package app

import (
	"context"
	"path"
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

// dirBrowserState is the shared state of the two remote folder
type dirBrowserState struct {
	open       *ui.Signal[bool]
	path       *ui.Signal[string]
	entries    *ui.Signal[[]transport.DirEntry]
	err        *ui.Signal[string]
	loading    *ui.Signal[bool]
	gen        int
	dialCancel context.CancelFunc
}

// newDirBrowserState makes a closed browser at the "." root
func newDirBrowserState() *dirBrowserState {
	return &dirBrowserState{
		open:    ui.NewSignal(false),
		path:    ui.NewSignal("."),
		entries: ui.NewSignalFunc([]transport.DirEntry(nil), func(x, y []transport.DirEntry) bool { return slices.Equal(x, y) }),
		err:     ui.NewSignal(""),
		loading: ui.NewSignal(false),
	}
}

// cleanRemoteBrowseRel clamps a browser-relative path to the
// project root: transport.CleanRel already rejects absolute
func cleanRemoteBrowseRel(rel string) string {
	cleaned, err := transport.CleanRel(rel)
	if err != nil {
		return "."
	}
	return cleaned
}

// showRemoteFolderBrowser opens the browser at the current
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
	a.remoteBrowse.gen++
	a.remoteBrowse.path.Set(".")
	a.remoteBrowseAbs.Set("")
	a.remoteBrowse.err.Set("")
	a.remoteBrowse.entries.Set(nil)
	a.remoteBrowse.open.Set(true)
	a.loadRemoteBrowseDir(".")
}

// closeRemoteFolderBrowser hides the browser and drops any
func (a *App) closeRemoteFolderBrowser() {
	if a.remoteBrowse == nil {
		return
	}
	a.remoteBrowse.gen++
	a.remoteBrowse.open.Set(false)
	a.remoteBrowse.entries.Set(nil)
	a.remoteBrowse.err.Set("")
	a.remoteBrowse.loading.Set(false)
	a.remoteBrowse.path.Set(".")
	a.remoteBrowseAbs.Set("")
}

// loadRemoteBrowseDir lists rel (relative to the current project
func (a *App) loadRemoteBrowseDir(rel string) {
	if a.proj == nil || a.proj.T == nil {
		return
	}
	t := a.proj.T
	rel = cleanRemoteBrowseRel(rel)
	a.remoteBrowse.gen++
	gen := a.remoteBrowse.gen
	a.remoteBrowse.path.Set(rel)
	a.remoteBrowse.err.Set("")
	a.remoteBrowse.loading.Set(true)
	a.remoteBrowse.entries.Set(nil)
	bg.Go(func() {
		entries, err := t.List(rel)
		a.postRun(func() {
			if gen != a.remoteBrowse.gen {
				return
			}
			a.remoteBrowse.loading.Set(false)
			if err != nil {
				a.remoteBrowse.err.Set(err.Error())
				return
			}
			var dirs []transport.DirEntry
			for _, e := range entries {
				if e.IsDir {
					dirs = append(dirs, e)
				}
			}
			sortBrowseDirs(dirs)
			a.remoteBrowse.entries.Set(dirs)
		})
	})
}

// navigateRemoteBrowser moves within the current project root
func (a *App) navigateRemoteBrowser(rel string) {
	a.loadRemoteBrowseDir(rel)
}

// sortBrowseDirs orders browser entries visible-first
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
func (a *App) confirmRemoteFolderBrowser() {
	if abs := strings.TrimSpace(a.remoteBrowseAbs.Peek()); abs != "" {
		a.switchRemoteFolder(abs)
		return
	}
	a.switchRemoteFolder(a.remoteBrowse.path.Peek())
}

// remoteFolderBrowserView is the floating card (sshPanel/picker
func (a *App) remoteFolderBrowserView() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(50),
		s.Padding(14, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(500), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusCard), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).OverlayShortcut(0, ui.KeyEscape, func() { a.closeRemoteFolderBrowser() }).Children(func() {
			ui.Text("Open Remote Folder").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.Text(func() string {
				if p := a.remoteBrowse.path.Get(); p != "." {
					return "Folder: " + p
				}
				return "Folder: . (current project root)"
			}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.Text("Folders under the current project root. For a folder elsewhere on this host, type its absolute path below.").Style(mutedText)
			ui.Show(func() bool { return a.remoteBrowse.loading.Get() }, func() {
				ui.Text("Loading…").Style(mutedText)
			})
			ui.Show(func() bool { return a.remoteBrowse.err.Get() != "" }, func() {
				ui.Text(a.remoteBrowse.err).Style(s.FontSize(12), s.TextColor(colError))
			})
			ui.ScrollView().Style(s.Height(240), s.Width(s.Fill)).Children(func() {
				ui.Dynamic(func() {
					ui.Show(func() bool { return a.remoteBrowse.path.Get() != "." }, func() {
						cur := cleanRemoteBrowseRel(a.remoteBrowse.path.Peek())
						a.browseDirRow(path.Dir(cur), "..", "remoteUp", false, func() {
							a.navigateRemoteBrowser(path.Dir(cur))
						})
					})
					for _, e := range a.remoteBrowse.entries.Get() {
						e := e
						cur := cleanRemoteBrowseRel(a.remoteBrowse.path.Peek())
						rel := e.Name
						if cur != "." {
							rel = path.Join(cur, e.Name)
						}
						a.browseDirRow(rel, e.Name, "remoteDir:"+rel, true, func() {
							a.navigateRemoteBrowser(rel)
						})
					}
					ui.Show(func() bool {
						return !a.remoteBrowse.loading.Get() && a.remoteBrowse.err.Get() == "" && len(a.remoteBrowse.entries.Get()) == 0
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
