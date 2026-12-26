package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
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
		a.toastMsg(locales.ToastRemoteNotConnectedReconnecting())
		a.remoteReconnect()
		return
	}
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg(locales.ToastRemoteOpenNoProject())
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

// loadRemoteBrowseDir lists entries for rel in the remote folder browser.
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
	ctx := a.gitCtx()
	bg.Go(func() {
		entries, err := t.List(ctx, rel)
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
		s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)), ui.Animate(motionMicro))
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

// remoteFolderBrowserView renders the remote folder browser overlay.
func (a *App) remoteFolderBrowserView() {
	// The folder browser is a floating quick overlay: no scrim.
	// styleBackdropMotion drives the root enter/exit fade that Show keys on.
	ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(50),
		styleBackdropMotion,
		s.Padding(14, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(500), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusCard), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}), styleDialogCardHeightMotion).OverlayShortcut(0, ui.KeyEscape, func() { a.closeRemoteFolderBrowser() }).Children(func() {
			ui.Text(locales.RemoteBrowserTitle()).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.Text(func() string {
				if p := a.remoteBrowse.path.Get(); p != "." {
					return locales.FolderLabel(p)
				}
				return locales.FolderLabel(".")
			}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.Show(func() bool { return a.remoteBrowse.loading.Get() }, func() {
				loadingLine(locales.PickerLoading())
			})
			ui.Show(func() bool { return a.remoteBrowse.err.Get() != "" }, func() {
				ui.Text(a.remoteBrowse.err).Style(s.FontSize(12), s.TextColor(colError))
			})
			type remoteDirItem struct {
				key      string
				rel      string
				name     string
				label    string
				isFolder bool
			}
			remoteDirRows := ui.NewMemoFunc(func() []remoteDirItem {
				cur := cleanRemoteBrowseRel(a.remoteBrowse.path.Get())
				entries := a.remoteBrowse.entries.Get()
				out := make([]remoteDirItem, 0, len(entries)+1)
				if cur != "." {
					parent := path.Dir(cur)
					out = append(out, remoteDirItem{key: "..", rel: parent, name: "..", label: "remoteUp", isFolder: false})
				}
				for _, e := range entries {
					rel := e.Name
					if cur != "." {
						rel = path.Join(cur, e.Name)
					}
					out = append(out, remoteDirItem{key: rel, rel: rel, name: e.Name, label: "remoteDir:" + rel, isFolder: true})
				}
				return out
			}, slices.Equal)
			ui.Show(func() bool { return len(remoteDirRows.Get()) > 0 }, func() {
				ui.List(remoteDirRows,
					func(it remoteDirItem) string { return it.key },
					func(it remoteDirItem, _ ui.ListRow) {
						a.browseDirRow(it.rel, it.name, it.label, it.isFolder, func() {
							a.navigateRemoteBrowser(it.rel)
						})
					}).Style(s.Height(240), s.Width(s.Fill)).RowHeight(28)
			})
			ui.Show(func() bool {
				return !a.remoteBrowse.loading.Get() && a.remoteBrowse.err.Get() == "" && len(a.remoteBrowse.entries.Get()) == 0
			}, func() {
				ui.Text(locales.RemoteBrowserNoSubfolders()).Style(mutedText)
			})
			input := ui.TextInput(a.remoteBrowseAbs)
			input.Placeholder(locales.RemotePlaceholderAbsPath())
			input.OnSubmit(func() { a.confirmRemoteFolderBrowser() })
			input.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape {
					a.closeRemoteFolderBrowser()
					return true
				}
				return false
			})
			input.Style(s.Width(460), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton(func() string {
					if a.remoteState.Get() == remoteStateConnected {
						return locales.RemoteBrowserOpenThis()
					}
					return locales.RemoteReconnect()
				}).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() {
					if a.remoteState.Peek() == remoteStateConnected {
						a.confirmRemoteFolderBrowser()
						return
					}
					a.closeRemoteFolderBrowser()
					a.remoteReconnect()
				})
				ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeRemoteFolderBrowser() })
			})
		})
	})
}

type preloadedFile struct {
	rel      string
	abs      string
	data     []byte
	info     transport.Info
	external bool
	ok       bool
}

// preloadLocationTarget reads an unopened jump target off the UI thread so
// jumpToLocation registers and renders it without blocking on SFTP.
func preloadLocationTarget(ctx context.Context, t transport.Transport, bufs *buffers.Manager, loc lsp.Location) preloadedFile {
	if t == nil || bufs == nil {
		return preloadedFile{}
	}
	if _, isLocal := t.(*transport.Local); isLocal {
		return preloadedFile{}
	}
	if rel, ok := t.URIToRel(loc.URI); ok {
		if _, open := bufs.Get(rel); open {
			return preloadedFile{}
		}
		data, info, err := bufs.FetchFile(ctx, rel)
		if err != nil {
			return preloadedFile{}
		}
		return preloadedFile{rel: rel, data: data, info: info, ok: true}
	}
	if abs, ok := t.AbsFromURI(loc.URI); ok {
		if _, open := bufs.Get(buffers.KeyForExternal(abs)); open {
			return preloadedFile{}
		}
		data, err := t.ReadAbs(abs)
		if err != nil {
			return preloadedFile{}
		}
		return preloadedFile{abs: abs, data: data, external: true, ok: true}
	}
	return preloadedFile{}
}

func (a *App) installPreloaded(pf preloadedFile) {
	if !pf.ok || a.bufs == nil {
		return
	}
	if pf.external {
		_, _ = a.bufs.OpenExternal(pf.abs, pf.data, int64(len(pf.data)), time.Time{})
		return
	}
	_, _ = a.bufs.OpenPreloaded(pf.rel, pf.data, pf.info)
}

// openRelAsync opens rel without stalling the UI thread on unopened remote
// files; local or already-open files stay synchronous.
func (a *App) openRelAsync(rel string, pos *editor.Pos, preview, pushJump bool) {
	a.openRelAsyncThen(rel, pos, preview, pushJump, nil)
}

// openRelAsyncThen is openRelAsync with a landing callback for callers
// that need the doc once it is actually open on the UI thread.
func (a *App) openRelAsyncThen(rel string, pos *editor.Pos, preview, pushJump bool, then func(*buffers.Doc)) {
	if a.bufs == nil || rel == "" {
		return
	}
	land := func(rel string, pos *editor.Pos) *buffers.Doc {
		var d *buffers.Doc
		if preview {
			if pushJump {
				a.pushCurrent()
			}
			d = a.openPreviewRel(rel, pos)
		} else {
			d = a.openRel(rel, pos, pushJump)
		}
		if then != nil {
			then(d)
		}
		return d
	}
	if _, open := a.bufs.Get(rel); open || a.proj == nil || a.proj.T == nil {
		land(rel, pos)
		return
	}
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		land(rel, pos)
		return
	}
	ticket := a.remoteOpenGen.Next()
	bundle := a.activeBundle
	bufs := a.bufs
	ctx := a.gitCtx()
	var posCopy *editor.Pos
	if pos != nil {
		p := *pos
		posCopy = &p
	}
	bg.Go(func() {
		data, info, err := fetchRemoteFileWithBase(ctx, bundle, bufs, rel)
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) || a.bufs != bufs {
				return
			}
			if err == nil {
				_, _ = bufs.OpenPreloaded(rel, data, info)
			}
			land(rel, posCopy)
		})
	})
}

// jumpToLocationMode opens the target of an LSP location, converting
// between editor-window, project-relative, and external targets.
func (a *App) jumpToLocationMode(loc lsp.Location, pin bool) {
	if ew := a.activeEditorWindow; ew != nil {
		if a.jumpToLocationInEditorWindow(ew, loc) {
			return
		}
	}
	if a.jumpNeedsPreload(loc) {
		a.preloadAndJump(loc, pin)
		return
	}
	a.jumpToLocationOpen(loc, pin)
}

// jumpToLocationOpen is the synchronous landing path, used directly
// for local/open targets and after a remote preload installed the doc.
func (a *App) jumpToLocationOpen(loc lsp.Location, pin bool) {
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg(locales.ToastDefinitionOutsideProject(loc.URI))
		return
	}
	if rel, ok := a.proj.T.URIToRel(loc.URI); ok {
		var d *buffers.Doc
		if pin {
			d = a.openRel(rel, nil, true)
		} else {
			a.pushCurrent()
			d = a.openPreviewRel(rel, nil)
		}
		if d == nil {
			return
		}
		a.gotoLocation(d, loc)
		return
	}
	if abs, ok := a.proj.T.AbsFromURI(loc.URI); ok {
		if d := a.openExternalAbs(abs); d != nil {
			a.gotoLocation(d, loc)
		}
		return
	}
	a.toastMsg(locales.ToastDefinitionOutsideProject(loc.URI))
}

// jumpNeedsPreload reports whether loc points at a remote file that is
// not open yet; those reads move off the UI thread before the jump.
func (a *App) jumpNeedsPreload(loc lsp.Location) bool {
	if a.proj == nil || a.proj.T == nil || a.bufs == nil {
		return false
	}
	t := a.proj.T
	if isLocalTransport(t) {
		return false
	}
	if rel, ok := t.URIToRel(loc.URI); ok {
		_, open := a.bufs.Get(rel)
		return !open
	}
	if abs, ok := t.AbsFromURI(loc.URI); ok {
		_, open := a.bufs.Get(buffers.KeyForExternal(abs))
		return !open
	}
	return false
}

// preloadAndJump fetches the target off the UI thread and lands the
// jump once the doc is installed, so remote navigation never stalls.
func (a *App) preloadAndJump(loc lsp.Location, pin bool) {
	ticket := a.remoteOpenGen.Next()
	bundle := a.activeBundle
	bufs := a.bufs
	t := a.proj.T
	ctx := a.gitCtx()
	bg.Go(func() {
		pf := preloadLocationTarget(ctx, t, bufs, loc)
		if pf.ok && !pf.external && bundle != nil {
			prefetchBaseRel(ctx, bundle, bundle.git, pf.rel)
		}
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) || a.bufs != bufs || a.proj == nil || a.proj.T != t {
				return
			}
			if pf.ok {
				a.installPreloaded(pf)
				a.jumpToLocationOpen(loc, pin)
				return
			}
			if ctx.Err() != nil {
				return
			}
			// Fall back to the sync path when preload failed (too large,
			// vanished) so the existing preview/error handling runs.
			a.jumpToLocationOpen(loc, pin)
		})
	})
}

// preloadDocThen fetches rel off the UI thread on remote transports and
// runs then on the UI thread once the doc is installed. Local or
// already-open docs run then synchronously.
func (a *App) preloadDocThen(rel string, then func()) {
	ticket := a.remoteOpenGen.Next()
	if a.bufs == nil || a.proj == nil || a.proj.T == nil || !a.saveIsRemote() {
		then()
		return
	}
	if _, open := a.bufs.Get(rel); open {
		then()
		return
	}
	bundle := a.activeBundle
	bufs := a.bufs
	ctx := a.gitCtx()
	bg.Go(func() {
		data, info, err := fetchRemoteFileWithBase(ctx, bundle, bufs, rel)
		a.postRun(func() {
			if !ticket.Current() || !a.bundleIsActive(bundle) || a.bufs != bufs {
				return
			}
			if err != nil && !errors.Is(err, buffers.ErrTooLarge) {
				if ctx.Err() == nil {
					a.toastError(err.Error())
				}
				return
			}
			if err == nil {
				_, _ = bufs.OpenPreloaded(rel, data, info)
			}
			then()
		})
	})
}
