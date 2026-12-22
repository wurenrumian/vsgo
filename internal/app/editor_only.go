package app

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// isEditorOnly reports the shell-less mode without subscribing (Peek).
func (a *App) isEditorOnly() bool {
	return a != nil && a.editorOnly != nil && a.editorOnly.Peek()
}

// IsEditorOnly is isEditorOnly for main.go's window options.
func (a *App) IsEditorOnly() bool { return a.isEditorOnly() }

// editorOnlyOn is the binding-context read (Get subscribes).
func (a *App) editorOnlyOn() bool {
	if a == nil || a.editorOnly == nil {
		return false
	}
	return a.editorOnly.Get()
}

func (a *App) setEditorOnly(v bool) {
	if a != nil && a.editorOnly != nil {
		a.editorOnly.Set(v)
	}
}

// queuePendingRoot replaces the queued first-View root, closing a
// superseded transport so re-launches on a not-yet-mounted window
// do not leak it.
func (a *App) queuePendingRoot(t transport.Transport, intent trustIntent) {
	if a.pendingRoot != nil && a.pendingRoot != t {
		_ = a.pendingRoot.Close()
	}
	a.pendingRoot = t
	a.pendingRootIntent = intent
}

// editorWindowTitle is the native title for an editor-only window.
func (a *App) editorWindowTitle() string {
	if len(a.pendingFiles) > 0 {
		return filepath.Base(a.pendingFiles[0])
	}
	if rel := a.focusedDocRel(); rel != "" {
		return filepath.Base(rel)
	}
	return "vsgo"
}

// editorOnlyView is the shell-less layout: a 32px file header over
// mainArea. The header pads right by the native overlay insets
// (TitleBarHidden puts window controls at the top-right).
func (a *App) editorOnlyView(c *ui.Context) {
	bar := c.TitleBar()
	ui.Column().Style(fill, s.Background(colFrameBG), ui.Animate(motionTheme), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
			b := bar.Get()
			return s.Of(s.Height(32), s.Width(s.Fill), s.Padding(0, max(b.Right, 8), 0, 8))
		}), s.Gap(8), s.Align(s.Center), s.Background(colTitleBG), ui.Animate(motionTheme)).Children(func() {
			if d := a.activeDoc(); d != nil {
				a.ensureDocSaveRev(d)
			}
			ui.Show(func() bool { return a.focusedDocModified() }, func() {
				ui.Text("●").Style(s.FontSize(10), s.TextColor(colorModified), s.NoShrink(true))
			})
			ui.Text(func() string {
				rel := a.focusedDocRel()
				if rel == "" {
					return ""
				}
				return filepath.Base(rel)
			}).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.NoShrink(true)).ContentTransition(motionContentFade)
			ui.Text(func() string { return a.focusedDocRel() }).Style(
				s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).ContentTransition(motionContentFade)
			btn := ui.Button(locales.TitlebarOpenFolder()).Style(styleFlatButton, s.Padding(0, 10), s.NoShrink(true))
			btn.Label(locales.TitlebarOpenFolder()).Tooltip(locales.EditorOnlyOpenFolderTip()).
				OnClick(func() { a.openFolder() })
		})
		a.mainArea()
	})
}

func (a *App) focusedDocModified() bool {
	rel := a.focusedDocRel()
	if rel == "" || a.bufs == nil {
		return false
	}
	d, ok := a.bufs.Get(rel)
	if !ok {
		return false
	}
	if d.State != nil {
		_ = d.State.Version()
	}
	if rev := a.docSaveRev(d); rev != nil {
		_ = rev.Get()
	}
	return d.Buffer.Modified()
}

// normalizeLaunchFiles keeps absolute local files, cleaned and
// de-duplicated in order; relative/empty entries are dropped.
func normalizeLaunchFiles(files []string) []string {
	out := make([]string, 0, len(files))
	seen := map[string]bool{}
	for _, f := range files {
		if f == "" || !filepath.IsAbs(f) {
			continue
		}
		f = filepath.Clean(f)
		key := f
		if caseInsensitiveLocalFS() {
			key = strings.ToLower(f)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

// splitRelativizable partitions files by whether they live under
// t's root (and URI-relativize); the rest are reported, never dropped
// silently.
func splitRelativizable(t transport.Transport, files []string) (ok, skipped []string) {
	if t == nil {
		return nil, append([]string(nil), files...)
	}
	root := t.RootAbs()
	for _, f := range files {
		rel, relOK := t.URIToRel(t.AbsURI(f))
		if root != "" && pathContainsAbs(root, f) && relOK && rel != "" && rel != "." &&
			rel != ".." && !strings.HasPrefix(rel, "../") {
			ok = append(ok, f)
		} else {
			skipped = append(skipped, f)
		}
	}
	return ok, skipped
}

func (a *App) toastSkippedLaunchFiles(skipped []string) {
	if len(skipped) == 0 {
		return
	}
	if a.toast == nil {
		// Pre-mount launch: queue for View's first frame.
		a.pendingSkippedFiles = append(a.pendingSkippedFiles, skipped...)
		return
	}
	names := make([]string, 0, len(skipped))
	for _, f := range skipped {
		names = append(names, filepath.Base(f))
	}
	a.toastMsg(locales.ToastSkippedOutsideFolder(strings.Join(names, ", ")))
}

// findEditorOnlyWindow returns a registered editor-only window, if any.
func (a *App) findEditorOnlyWindow() *App {
	for _, other := range a.ensureHub().targets() {
		if other != nil && other.isEditorOnly() {
			return other
		}
	}
	if a.isEditorOnly() {
		return a
	}
	return nil
}

// OpenFileOnlyLaunch routes a pure file launch. A file owned by an
// open project focuses its owner (existing behavior); otherwise the
// file opens in an editor-only window rooted (invisibly) at its
// parent dir: the current window when it has no project and no new
// window was asked for, an existing editor-only window when there is
// one, else a fresh editor-only window.
func (a *App) OpenFileOnlyLaunch(files []string, newWindow bool) {
	a.OpenFileOnlyLaunchAt(files, newWindow, nil)
}

// OpenFileOnlyLaunchAt is OpenFileOnlyLaunch plus 0-based landings
// keyed by absolute file path.
func (a *App) OpenFileOnlyLaunchAt(files []string, newWindow bool, pos map[string]editor.Pos) {
	files = normalizeLaunchFiles(files)
	if len(files) == 0 {
		return
	}
	target := a.ActiveOrSelf()
	if target == nil {
		target = a
	}
	// -n forces a new editor window: owner-focus and reuse below are
	// skipped. Owned by an open project (a synthetic editor root
	// counts as its window's own) otherwise focuses the owner.
	reuseMissed := false
	if !newWindow {
		for _, f := range files {
			owner := target.ownerForAbsFile(f)
			if owner == nil {
				continue
			}
			if owner != target {
				target.Orchestrator().activateSlot(owner.slotID())
			}
			owner.activateBundleByKey(owner.bundleKeyForAbsFile(f))
			owner.seedPendingFilePos(pos)
			if owner.proj != nil && owner.proj.T != nil {
				_, skipped := splitRelativizable(owner.proj.T, files)
				owner.openLaunchFiles(files)
				owner.toastSkippedLaunchFiles(skipped)
			} else {
				owner.openLaunchFiles(files)
			}
			return
		}
		// Reuse an existing editor-only window when the files fit its
		// root; when none fit, fall through to a fresh editor-only
		// window rooted at the file's parent directory.
		if eo := target.findEditorOnlyWindow(); eo != nil {
			var root transport.Transport
			if eo.proj != nil {
				root = eo.proj.T
			} else if eo.pendingRoot != nil {
				root = eo.pendingRoot
			}
			opened, skipped := splitRelativizable(root, files)
			if len(opened) == 0 {
				reuseMissed = true
			} else {
				if eo != target {
					target.Orchestrator().activateSlot(eo.slotID())
				}
				eo.seedPendingFilePos(pos)
				if eo.proj != nil {
					eo.openLaunchFiles(opened)
				} else {
					eo.pendingFiles = append(eo.pendingFiles, opened...)
				}
				eo.toastSkippedLaunchFiles(skipped)
				return
			}
		}
	}
	rootDir := filepath.Dir(files[0])
	lt, err := transport.NewLocal(rootDir)
	if err != nil {
		target.toastError(err.Error())
		return
	}
	opened, skipped := splitRelativizable(lt, files)
	if len(opened) == 0 {
		_ = lt.Close()
		target.toastMsg(locales.ToastNoLaunchFilesOpened())
		return
	}
	hasEntries := a.orchestrator != nil && a.orchestrator.len() > 0
	// A reuse miss must mint a new window, not convert target in
	// place: queuing the new root on target would close the existing
	// editor-only window's pending root.
	if !reuseMissed && target.proj == nil && (!newWindow || !hasEntries) {
		target.setEditorOnly(true)
		target.pendingEditorRoot = true
		target.queuePendingRoot(lt, trustIntentExplicitLocal)
		target.seedPendingFilePos(pos)
		target.pendingFiles = append(target.pendingFiles, opened...)
		if target.viewCtx != nil {
			// View already mounted: consume the pending queue the
			// same way its pending block would.
			t := target.pendingRoot
			intent := target.pendingRootIntent
			target.pendingRoot = nil
			target.pendingRootIntent = trustIntentRestore
			target.openProjectIntent(t, intent)
			pf := target.pendingFiles
			target.pendingFiles = nil
			target.openLaunchFiles(pf)
		}
		target.toastSkippedLaunchFiles(skipped)
		return
	}
	if e := target.Orchestrator().openEditorOnlyWindow(target, lt, opened); e != nil && e.app != nil {
		e.app.seedPendingFilePos(pos)
		target.Orchestrator().activateSlot(e.app.slotID())
	}
	target.toastSkippedLaunchFiles(skipped)
}
