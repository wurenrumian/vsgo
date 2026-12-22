package app

import (
	"context"
	"fmt"
	"path"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// fileContextMenu is the explorer tree's right-click menu for a node
func (a *App) fileContextMenu(m *ui.Menu, n workspace.Node) {
	styleMenu(m)
	if !n.IsDir {
		m.Item(locales.MenuOpen()).OnClick(func() { a.openRelAsync(n.Rel, nil, false, false) })
		m.Item(locales.MenuOpenToSide()).OnClick(func() { a.openFileToSide(n.Rel) })
		if a.gitState != nil && a.gitState.status != nil {
			if st := a.gitState.status.Peek(); st != nil && st.Files[n.Rel].Conflict {
				m.Item(locales.MenuShowConflict()).OnClick(func() { a.openConflictDiff(n.Rel) })
			}
		}
		m.Item(locales.MenuRevealInExplorer()).OnClick(func() { a.revealRel(n.Rel) })
		m.Item(a.languageMenuLabel(n.Rel)).OnClick(func() { a.openLanguagePicker(n.Rel) })
		m.Separator()
	}
	m.Item(locales.MenuCopyPath()).OnClick(func() { a.copyText(a.proj.T.RelToAbs(n.Rel)) })
	m.Item(locales.MenuCopyRelativePath()).OnClick(func() { a.copyText(n.Rel) })
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		m.Item(osRevealMenuLabel(runtime.GOOS)).OnClick(func() { a.revealInOSFileManager(n.Rel) })
	}
	m.Separator()
	dir := n.Rel
	if !n.IsDir {
		dir = path.Dir(n.Rel)
	}
	m.Item(locales.MenuNewFile()).OnClick(func() { a.promptNewFile(dir) })
	m.Item(locales.MenuNewFolder()).OnClick(func() { a.promptNewFolder(dir) })
	if n.Rel != "." {
		m.Separator()
		m.Item(locales.MenuCopy()).OnClick(func() { a.copyTreeNode(n) })
		if len(a.treeClipRels) > 0 {
			m.Item(locales.MenuPaste()).OnClick(func() { a.pasteTreeIntoDir(dir) })
		}
		if a.treeMulti == nil || a.treeMulti.PeekLen() <= 1 || n.Rel == a.effectiveTreeAnchor() {
			m.Item(locales.MenuRename()).OnClick(func() { a.startTreeRename(n) })
		}
		delLabel := locales.DialogDelete()
		if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 && a.treeMulti.PeekHas(n.Rel) {
			delLabel = fmt.Sprintf("Delete %d Items", a.treeMulti.PeekLen())
		}
		m.Item(delLabel).OnClick(func() { a.deleteNode(n) })
	}
}

func (a *App) copyText(text string) {
	ui.Current().Clipboard().SetText(text)
	a.toastMsg(locales.ToastFileCopied())
}

func osRevealMenuLabel(goos string) string {
	switch goos {
	case "windows":
		return locales.FileopsRevealExplorer()
	case "darwin":
		return locales.FileopsRevealFinder()
	default:
		return locales.FileopsRevealContaining()
	}
}

func (a *App) revealInOSFileManager(rel string) {
	if a.proj == nil || a.proj.T == nil {
		return
	}
	abs := a.proj.T.RelToAbs(rel)
	name, args := revealCommandFor(runtime.GOOS, abs)
	if err := startRevealCmd(name, args...); err != nil {
		a.toastError(locales.ToastRevealPathError(abs, err.Error()))
	}
}

// copyActiveFilePath copies the active doc's absolute (or, when
// relative, project-relative) path; external/untitled docs have none.
func (a *App) copyActiveFilePath(relative bool) {
	d := a.activeDoc()
	if d == nil || d.External() || d.Untitled() {
		a.toastMsg(locales.ToastNoActiveFileToCopy())
		return
	}
	if relative {
		a.copyText(d.Rel)
		return
	}
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg(locales.ToastNoActiveFileToCopy())
		return
	}
	a.copyText(a.proj.T.RelToAbs(d.Rel))
}

// revealActiveInOSFileManager reveals the active doc in the OS file
// manager; external/untitled/remote docs have no local path to reveal.
func (a *App) revealActiveInOSFileManager() {
	d := a.activeDoc()
	if d == nil || a.proj == nil || a.proj.T == nil || d.External() || d.Untitled() {
		a.toastMsg(locales.ToastCannotRevealInOsFileManager())
		return
	}
	if _, isLocal := a.proj.T.(*transport.Local); !isLocal {
		a.toastMsg(locales.ToastCannotRevealInOsFileManager())
		return
	}
	a.revealInOSFileManager(d.Rel)
}

func (a *App) copyTreeSelection() bool {
	nodes := a.treeSelectedNodes()
	if len(nodes) == 0 {
		return false
	}
	rels := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.Rel != "" && n.Rel != "." {
			rels = append(rels, n.Rel)
		}
	}
	if len(rels) == 0 {
		return false
	}
	a.treeClipRels = rels
	a.toastMsg(locales.ToastFileCopied())
	return true
}

func (a *App) copyTreeNode(n workspace.Node) {
	if a.treeMulti != nil && a.treeMulti.PeekLen() > 1 && a.treeMulti.PeekHas(n.Rel) {
		a.copyTreeSelection()
		return
	}
	if n.Rel == "" || n.Rel == "." {
		return
	}
	a.treeClipRels = []string{n.Rel}
	a.toastMsg(locales.ToastFileCopied())
}

func (a *App) pasteTreeSelection() bool {
	if len(a.treeClipRels) == 0 {
		return false
	}
	a.pasteTreeIntoDir(a.treeTargetDir())
	return true
}

// uniqueCopyRel picks a non-colliding copy target under dstDir ("a copy.go", "a copy 2.go", ...).
func uniqueCopyRel(ctx context.Context, t transport.Transport, dstDir, base string, isDir bool) (string, error) {
	ext := ""
	stem := base
	if !isDir {
		if i := strings.LastIndex(base, "."); i > 0 {
			stem, ext = base[:i], base[i:]
		}
	}
	cand, err := joinRel(dstDir, base)
	if err != nil {
		return "", err
	}
	if _, serr := t.Stat(ctx, cand); serr != nil {
		return cand, nil
	}
	for n := 1; n < 1000; n++ {
		name := stem + " copy" + ext
		if n > 1 {
			name = fmt.Sprintf("%s copy %d%s", stem, n, ext)
		}
		cand, err = joinRel(dstDir, name)
		if err != nil {
			return "", err
		}
		if _, serr := t.Stat(ctx, cand); serr != nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("too many copies of %s", base)
}

func copyRelRecursive(ctx context.Context, t transport.Transport, srcRel, dstRel string, depth int) error {
	if depth > 32 {
		return fmt.Errorf("copy depth limit exceeded at %s", srcRel)
	}
	info, err := t.Stat(ctx, srcRel)
	if err != nil {
		return err
	}
	if !info.IsDir {
		data, err := t.Read(ctx, srcRel)
		if err != nil {
			return err
		}
		return t.Write(ctx, dstRel, data)
	}
	if dstRel == srcRel || strings.HasPrefix(dstRel, srcRel+"/") {
		return fmt.Errorf("cannot copy folder %s into itself", srcRel)
	}
	if err := t.MkdirAll(dstRel); err != nil {
		return err
	}
	entries, err := t.List(ctx, srcRel)
	if err != nil {
		return err
	}
	for _, e := range entries {
		childSrc, err := joinRel(srcRel, e.Name)
		if err != nil {
			return err
		}
		childDst, err := joinRel(dstRel, e.Name)
		if err != nil {
			return err
		}
		if err := copyRelRecursive(ctx, t, childSrc, childDst, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) pasteTreeIntoDir(dstDir string) {
	if a.proj == nil || a.proj.T == nil || len(a.treeClipRels) == 0 {
		return
	}
	sources := append([]string(nil), a.treeClipRels...)
	t, bundle := a.proj.T, a.activeBundle
	ctx := a.gitCtx()
	runPaste := func() ([]string, error) {
		var created []string
		for _, src := range sources {
			info, err := t.Stat(ctx, src)
			if err != nil {
				return created, err
			}
			dst, err := uniqueCopyRel(ctx, t, dstDir, path.Base(src), info.IsDir)
			if err != nil {
				return created, err
			}
			if err := copyRelRecursive(ctx, t, src, dst, 0); err != nil {
				return created, err
			}
			created = append(created, dst)
		}
		return created, nil
	}
	finish := func(created []string, err error) {
		if !a.bundleTransportActive(bundle, t) {
			return
		}
		if len(created) > 0 {
			a.invalidateTree()
			if dstDir != "" && dstDir != "." {
				a.treeOpen.Add(dstDir)
			}
			last := created[len(created)-1]
			a.revealGuard = true
			a.treeSel.Set(last)
			a.seedTreeMulti(last)
			a.revealGuard = false
			a.saveSessionSoon()
		}
		if err != nil {
			a.toastError(err.Error())
		}
	}
	if _, isLocal := t.(*transport.Local); !isLocal {
		bg.Go(func() {
			created, err := runPaste()
			a.postRun(func() { finish(created, err) })
		})
		return
	}
	created, err := runPaste()
	finish(created, err)
}

// invalidateTree drops cached listings and re-renders the tree.
func (a *App) invalidateTree() {
	a.dirPrefetching = nil
	if a.activeBundle != nil {
		a.activeBundle.invalidateFileList()
	}
	if a.proj != nil {
		a.proj.Invalidate()
		if a.remoteHost != nil && a.remoteHost.Peek() != "" {
			a.prefetchTree(a.gitCtx(), a.proj)
		}
	}
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.pruneTreeMulti()
}

// joinRel joins dir+name as a clean project-relative slash path.
func joinRel(dir, name string) (string, error) {
	joined := strings.Trim(name, "/")
	if dir != "." && dir != "" {
		joined = dir + "/" + joined
	}
	return transport.CleanRel(joined)
}

// treeTargetDir returns the target directory for New File/Folder actions.
func (a *App) treeTargetDir() string {
	sel := a.effectiveTreeAnchor()
	if sel == "" || a.proj == nil {
		return "."
	}
	if n, ok := a.proj.Find(sel); ok {
		if n.IsDir {
			return n.Rel
		}
		if d := path.Dir(n.Rel); d != "" && d != "/" {
			return d
		}
	}
	return "."
}

// newInPromptTitle names the target directory for the
// create prompts: "New File in src/" vs plain "New File" at root.
func newInPromptTitle(kind, dir string) string {
	if dir == "" || dir == "." {
		return kind
	}
	return locales.FileopsNewInTitle(kind, strings.TrimSuffix(dir, "/")+"/")
}

func (a *App) promptNewFile(dir string) {
	a.openPrompt(newInPromptTitle(locales.ExplorerNewFile(), dir), "", func(name string) {
		if name == "" || a.proj == nil || a.proj.T == nil {
			return
		}
		rel, err := joinRel(dir, name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		t, bundle := a.proj.T, a.activeBundle
		ctx := a.gitCtx()
		if _, isLocal := t.(*transport.Local); !isLocal {
			bg.Go(func() {
				msg, ok := "", true
				if _, err := t.Stat(ctx, rel); err == nil {
					msg, ok = locales.ToastFileAlreadyExists(rel), false
				} else if p := path.Dir(rel); p != "." {
					if err := t.MkdirAll(p); err != nil {
						msg, ok = err.Error(), false
					}
				}
				if ok {
					if err := t.Write(ctx, rel, []byte{}); err != nil {
						msg, ok = err.Error(), false
					}
				}
				a.postRun(func() {
					if !a.bundleTransportActive(bundle, t) {
						return
					}
					if !ok {
						a.toastMsg(msg)
						return
					}
					a.invalidateTree()
					if dir != "." {
						a.treeOpen.Add(dir)
					}
					a.openRelAsync(rel, nil, false, false)
				})
			})
			return
		}
		if _, err := t.Stat(ctx, rel); err == nil {
			a.toastMsg(locales.ToastFileAlreadyExists(rel))
			return
		}
		if p := path.Dir(rel); p != "." {
			if err := t.MkdirAll(p); err != nil {
				a.toastMsg(err.Error())
				return
			}
		}
		if err := t.Write(ctx, rel, []byte{}); err != nil {
			a.toastMsg(err.Error())
			return
		}
		a.invalidateTree()
		if dir != "." {
			a.treeOpen.Add(dir)
		}
		a.openRel(rel, nil, false)
	})
}

func (a *App) promptNewFolder(dir string) {
	a.openPrompt(newInPromptTitle(locales.ExplorerNewFolder(), dir), "", func(name string) {
		if name == "" || a.proj == nil || a.proj.T == nil {
			return
		}
		rel, err := joinRel(dir, name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		t, bundle := a.proj.T, a.activeBundle
		if _, isLocal := t.(*transport.Local); !isLocal {
			bg.Go(func() {
				err := t.MkdirAll(rel)
				a.postRun(func() {
					if !a.bundleTransportActive(bundle, t) {
						return
					}
					if err != nil {
						a.toastMsg(err.Error())
						return
					}
					a.invalidateTree()
					if dir != "." {
						a.treeOpen.Add(dir)
					}
					a.treeOpen.Add(rel)
					a.saveSessionSoon()
				})
			})
			return
		}
		if err := t.MkdirAll(rel); err != nil {
			a.toastMsg(err.Error())
			return
		}
		a.invalidateTree()
		if dir != "." {
			a.treeOpen.Add(dir)
		}
		a.treeOpen.Add(rel)
		a.saveSessionSoon()
	})
}

func (a *App) openPrompt(title, initial string, done func(string)) {
	a.promptTitle.Set(title)
	a.promptInput.Set(initial)
	a.promptDone = done
	a.promptOpen.Set(true)
}

func (a *App) submitPrompt() {
	done := a.promptDone
	a.promptDone = nil
	a.promptOpen.Set(false)
	if done != nil {
		done(strings.TrimSpace(a.promptInput.Peek()))
	}
}

func (a *App) cancelPrompt() {
	a.promptDone = nil
	a.promptOpen.Set(false)
	a.focusActiveEditor()
}

// promptPanel is the inline input row under the tab bar (the rename
// panel's sibling, for file operations).
func (a *App) promptPanel() {
	ui.Row().Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), styleCollapseVertMotion).Children(func() {
		ui.Text(func() string { return a.promptTitle.Get() + ":" }).Style(s.FontSize(13), s.TextColor(colChromeText))
		input := ui.TextInput(a.promptInput)
		input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
		input.Focus()
		input.OnSubmit(func() { a.submitPrompt() })
		input.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.cancelPrompt()
				return true
			}
			return false
		})
		ui.Button(locales.DialogOk()).Style(styleBoxButton).OnClick(func() { a.submitPrompt() })
		ui.Button(locales.DialogCancel()).Style(styleBoxButton).OnClick(func() { a.cancelPrompt() })
	})
}

// saveAs picks a target and
// redirects the active doc to it via saveAsTo. Local projects use
func (a *App) saveAs() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.saveAsFor(d)
}

// saveAsFor runs Save As for the given explicit document.
func (a *App) saveAsFor(d *buffers.Doc) {
	if d == nil || d.External() || d.IsImage || d.IsBinary || a.proj == nil || a.proj.T == nil {
		return
	}
	initialRel := d.Rel
	if d.Untitled() {
		initialRel = "untitled.txt"
	}
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		chosen, ok := a.pickSaveAs(a.proj.T.RelToAbs(initialRel))
		if !ok || chosen == "" {
			return
		}
		rel, inside := a.proj.T.URIToRel(a.proj.T.AbsURI(chosen))
		if !inside {
			a.toastMsg(locales.ToastFileSaveAsInsideProject())
			return
		}
		a.saveAsToDoc(d, rel)
		return
	}
	a.openPrompt(locales.DialogSaveAs(), initialRel, func(s string) {
		if s != "" {
			a.saveAsToDoc(d, s)
		}
	})
}

// pickSaveAs shows the native save dialog (or the test seam),
// seeded with the current file's absolute path.
func (a *App) pickSaveAs(initialAbs string) (string, bool) {
	if a.saveAsDialog != nil {
		return a.saveAsDialog(initialAbs)
	}
	p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: locales.FileopsSaveAsTitle(), DefaultPath: initialAbs})
	if err != nil {
		return "", false
	}
	return p, p != ""
}

// saveAsToDoc writes the doc's buffer to the project-relative
func (a *App) saveAsTo(target string) {
	a.saveAsToDoc(a.activeDoc(), target)
}

// saveAsToDoc is saveAsTo for an explicit doc.
func (a *App) saveAsToDoc(d *buffers.Doc, target string) {
	if d == nil || d.External() || d.IsImage || d.IsBinary || d.Truncated || a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return
	}
	target, err := transport.CleanRel(strings.ReplaceAll(strings.TrimSpace(target), "\\", "/"))
	if err != nil || target == "." {
		a.toastMsg(locales.ToastFileSaveAsInsideProject())
		return
	}
	if target == d.Rel {
		a.pinEditedPreview(d)
		a.saveDocMode(d, true)
		return
	}
	ctx := a.gitCtx()
	if _, isLocal := a.proj.T.(*transport.Local); !isLocal {
		t := a.proj.T
		bundle := a.activeBundle
		bufs := a.bufs
		bg.Go(func() {
			_, statErr := t.Stat(ctx, target)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) || ctx.Err() != nil || a.bufs != bufs || a.proj == nil || a.proj.T != t {
					return
				}
				if statErr == nil && !a.confirmCloseRemote(locales.DialogOverwriteConfirm(target), locales.DialogOverwrite()) {
					return
				}
				a.writeRemoteSaveAs(d, target, bundle, t, bufs, ctx)
			})
		})
		return
	}
	if _, err := a.proj.T.Stat(ctx, target); err == nil {
		if !a.confirmCloseRemote(locales.DialogOverwriteConfirm(target), locales.DialogOverwrite()) {
			return
		}
	}
	a.finishSaveAsToDoc(d, target)
}

func (a *App) finishSaveAsToDoc(d *buffers.Doc, target string) {
	if p := path.Dir(target); p != "." {
		if err := a.proj.T.MkdirAll(p); err != nil {
			a.toastMsg(err.Error())
			return
		}
	}
	oldRel := d.Rel
	oldURI := d.URI()
	if a.lspm != nil {
		a.lspm.Untrack(oldURI)
	}
	if err := a.bufs.SaveAs(d, target); err != nil {
		if a.lspm != nil {
			a.lspm.Track(d)
		}
		a.toastMsg(err.Error())
		return
	}
	a.afterSaveAsToDoc(d, oldRel, target)
}

// writeRemoteSaveAs creates the target directory, writes the buffer and
// re-keys the doc off the UI thread, then finishes the UI wiring.
func (a *App) writeRemoteSaveAs(d *buffers.Doc, target string, bundle *projectBundle, t transport.Transport, bufs *buffers.Manager, ctx context.Context) {
	oldRel := d.Rel
	oldURI := d.URI()
	lspm := a.lspm
	bg.Go(func() {
		if p := path.Dir(target); p != "." {
			if err := t.MkdirAll(p); err != nil {
				a.postRun(func() {
					if a.bundleIsActive(bundle) && a.bufs == bufs && ctx.Err() == nil {
						a.toastMsg(err.Error())
					}
				})
				return
			}
		}
		w, err := bufs.WriteAsContext(ctx, d, target)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) || a.bufs != bufs || ctx.Err() != nil {
				return
			}
			if err != nil {
				a.toastMsg(err.Error())
				return
			}
			if lspm != nil {
				lspm.Untrack(oldURI)
			}
			if err := bufs.FinishSaveAs(d, target, w); err != nil {
				if lspm != nil {
					lspm.Track(d)
				}
				a.toastMsg(err.Error())
				return
			}
			a.afterSaveAsToDoc(d, oldRel, target)
		})
	})
}

func (a *App) afterSaveAsToDoc(d *buffers.Doc, oldRel, target string) {
	a.bumpDocSaveRev(d)
	delete(a.langOverrides, oldRel)
	d.SetLangOverride("")
	d.Buffer.SetLanguage(buffers.SyntaxLanguageFor(target))
	if a.lspm != nil {
		a.lspm.Track(d)
	}
	delete(a.wired, oldRel)
	a.wireEditor(d)
	a.evictDocSymbols(oldRel)
	d.Transient = false
	if a.previewRel == oldRel {
		a.previewRel = ""
	}
	a.closeMarkdownPreviewTab(oldRel)
	a.rekeyGroupTabs(oldRel, target)
	if a.gitState.blameInlayRel == oldRel {
		a.clearBlameInlays()
	}
	if a.gitState.blameRel.Peek() == oldRel {
		a.gitState.blameRel.Set("")
	}
	a.tabs.Set(a.bufs.Docs())
	a.activateTab(target)
	a.attachBase(d)
	a.noteRecentFile(target)
	a.invalidateTree()
	a.refreshGitSoon()
	a.saveSessionSoon()
}
