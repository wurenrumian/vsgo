package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"

	"vsgo/internal/procutil"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// fileContextMenu is the explorer tree's right-click menu for a node
func (a *App) fileContextMenu(m *ui.Menu, n workspace.Node) {
	if !n.IsDir {
		m.Item("Open").OnClick(func() { a.openRel(n.Rel, nil, false) })
		m.Item("Open to the Side").OnClick(func() { a.openFileToSide(n.Rel) })
		m.Item("Copy Path").OnClick(func() { a.copyText(a.proj.T.RelToAbs(n.Rel)) })
		m.Item("Copy Relative Path").OnClick(func() { a.copyText(n.Rel) })
		m.Item("Reveal in Explorer").OnClick(func() { a.revealRel(n.Rel) })
		m.Item(a.languageMenuLabel(n.Rel)).OnClick(func() { a.openLanguagePicker(n.Rel) })
		m.Separator()
	}
	dir := n.Rel
	if !n.IsDir {
		dir = path.Dir(n.Rel)
	}
	m.Item("New File…").OnClick(func() { a.promptNewFile(dir) })
	m.Item("New Folder…").OnClick(func() { a.promptNewFolder(dir) })
	if n.Rel != "." {
		m.Separator()
		m.Item("Rename…").OnClick(func() { a.startTreeRename(n) })
		m.Item("Delete").OnClick(func() { a.deleteNode(n) })
	}
}

func (a *App) copyText(text string) {
	ui.Current().Clipboard().SetText(text)
	a.toastMsg("Copied")
}

// invalidateTree drops cached listings and re-renders the tree.
func (a *App) invalidateTree() {
	a.dirPrefetching = nil
	if a.proj != nil {
		a.proj.Invalidate()
		if a.remoteHost != nil && a.remoteHost.Peek() != "" {
			a.prefetchTree(a.gitCtx(), a.proj)
		}
	}
	a.rootsVersion.Update(func(v int) int { return v + 1 })
}

// joinRel joins dir+name as a clean project-relative slash path.
func joinRel(dir, name string) (string, error) {
	joined := strings.Trim(name, "/")
	if dir != "." && dir != "" {
		joined = dir + "/" + joined
	}
	return transport.CleanRel(joined)
}

// treeTargetDir is the directory a toolbar "New File/Folder" lands in:
// the selected tree folder, the folder of the selected file, or the
func (a *App) treeTargetDir() string {
	sel := a.treeSel.Peek()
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
	return kind + " in " + strings.TrimSuffix(dir, "/") + "/"
}

func (a *App) promptNewFile(dir string) {
	a.openPrompt(newInPromptTitle("New File", dir), "", func(name string) {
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
				msg, ok := "", true
				if _, err := t.Stat(rel); err == nil {
					msg, ok = rel+" already exists", false
				} else if p := path.Dir(rel); p != "." {
					if err := t.MkdirAll(p); err != nil {
						msg, ok = err.Error(), false
					}
				}
				if ok {
					if err := t.Write(rel, []byte{}); err != nil {
						msg, ok = err.Error(), false
					}
				}
				a.postRun(func() {
					if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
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
					a.openRel(rel, nil, false)
				})
			})
			return
		}
		if _, err := t.Stat(rel); err == nil {
			a.toastMsg(rel + " already exists")
			return
		}
		if p := path.Dir(rel); p != "." {
			if err := t.MkdirAll(p); err != nil {
				a.toastMsg(err.Error())
				return
			}
		}
		if err := t.Write(rel, []byte{}); err != nil {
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
	a.openPrompt(newInPromptTitle("New Folder", dir), "", func(name string) {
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
					if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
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

func (a *App) ensureTreeRenameSigs() {
	if a.treeRenameRel == nil {
		a.treeRenameRel = ui.NewSignal("")
	}
	if a.treeRenameInput == nil {
		a.treeRenameInput = ui.NewSignal("")
	}
	if a.treeSel == nil {
		a.treeSel = ui.NewSignal("")
	}
}

// startTreeRename begins an inline rename of n in the explorer row:
// the row swaps its label for an input seeded with the base name.
func (a *App) startTreeRename(n workspace.Node) {
	if n.Rel == "" || n.Rel == "." {
		return
	}
	a.ensureTreeRenameSigs()
	a.revealGuard = true
	a.treeSel.Set(n.Rel)
	a.revealGuard = false
	a.treeRenameInput.Set(n.Name)
	a.treeRenameRel.Set(n.Rel)
}

func (a *App) cancelTreeRename() {
	if a.treeRenameInput != nil {
		a.treeRenameInput.Set("")
	}
	if a.treeRenameRel != nil {
		a.treeRenameRel.Set("")
	}
	if a.treeEl != nil {
		a.treeEl.Focus()
	}
}

// commitTreeRename applies the inline input to the renaming node.
func (a *App) commitTreeRename() {
	if a.treeRenameRel == nil || a.treeRenameInput == nil {
		return
	}
	rel := a.treeRenameRel.Peek()
	if rel == "" || a.proj == nil {
		a.cancelTreeRename()
		return
	}
	name := a.treeRenameInput.Peek()
	a.cancelTreeRename()
	if n, ok := a.proj.Find(rel); ok {
		a.applyTreeRename(n, name)
	}
}

// applyTreeRename renames n to name in its parent directory: dirty
// open docs refuse it, clean ones close and reopen at the new rel.
func (a *App) applyTreeRename(n workspace.Node, name string) {
	name = strings.TrimSpace(name)
	if name == "" || name == n.Name || a.proj == nil || a.proj.T == nil {
		return
	}
	newRel, err := joinRel(path.Dir(n.Rel), name)
	if err != nil {
		a.toastMsg(err.Error())
		return
	}
	var reopen []string
	wasActive := ""
	if a.bufs != nil {
		active := ""
		if d := a.activeDocPeek(); d != nil {
			active = d.Rel
		}
		for _, d := range a.bufs.Docs() {
			if d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/") {
				if d.Buffer.Modified() {
					a.toastMsg("Save the file before renaming it.")
					return
				}
				reopen = append(reopen, d.Rel)
				if d.Rel == active {
					wasActive = d.Rel
				}
			}
		}
	}
	for _, rel := range reopen {
		a.closeDocNow(rel)
	}
	newPathOf := func(old string) string {
		if old == n.Rel {
			return newRel
		}
		return newRel + strings.TrimPrefix(old, n.Rel)
	}
	if a.watcher != nil {
		a.watcher.unwatchSubtree(n.Rel)
	}
	t, bundle := a.proj.T, a.activeBundle
	applyRename := func() {
		wasOpen := a.treeOpen != nil && a.treeOpen.Has(n.Rel)
		a.invalidateTree()
		if p := path.Dir(newRel); p != "." {
			a.treeOpen.Add(p)
		}
		if wasOpen {
			a.treeOpen.Delete(n.Rel)
			a.treeOpen.Add(newRel)
		}
		ordered := reopen
		if wasActive != "" {
			ordered = nil
			for _, rel := range reopen {
				if rel != wasActive {
					ordered = append(ordered, rel)
				}
			}
			ordered = append(ordered, wasActive)
		}
		for _, rel := range ordered {
			a.openRel(newPathOf(rel), nil, false)
		}
		a.revealGuard = true
		a.treeSel.Set(newRel)
		a.revealGuard = false
		a.saveSessionSoon()
	}
	if _, isLocal := t.(*transport.Local); !isLocal {
		bg.Go(func() {
			rerr := t.Rename(n.Rel, newRel)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) || a.proj == nil || a.proj.T != t {
					return
				}
				if rerr != nil {
					a.toastMsg("rename: " + rerr.Error())
					return
				}
				applyRename()
			})
		})
		return
	}
	if err := t.Rename(n.Rel, newRel); err != nil {
		a.toastMsg("rename: " + err.Error())
		return
	}
	applyRename()
}

func supportsRecycleBinOn(isLocal bool, goos string) bool {
	return isLocal && goos == "windows"
}

func supportsRecycleBin(isLocal bool) bool {
	return supportsRecycleBinOn(isLocal, runtime.GOOS)
}

func (a *App) deleteNode(n workspace.Node) {
	if a.proj == nil {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if (d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/")) && d.Buffer.Modified() {
				a.toastMsg("Save or close the file first.")
				return
			}
		}
	}
	// Capture transport + bundle on the UI thread: the delete runs
	t := a.proj.T
	bundle := a.activeBundle
	_, isLocal := t.(*transport.Local)
	canRecycle := supportsRecycleBin(isLocal)
	confirmMsg := fmt.Sprintf("Delete %s permanently? This cannot be undone.", n.Rel)
	if canRecycle {
		confirmMsg = fmt.Sprintf("Delete %s? It will be moved to the Recycle Bin.", n.Rel)
	}
	if !confirmAction(a, confirmMsg, "Delete") {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/") {
				a.closeDocNow(d.Rel)
			}
		}
	}
	if bundle != nil && bundle.watcher != nil {
		bundle.watcher.unwatchSubtree(n.Rel)
	} else if a.watcher != nil {
		a.watcher.unwatchSubtree(n.Rel)
	}
	bg.Go(func() { a.performDeleteCaptured(t, bundle, n.Rel, n.IsDir, isLocal, canRecycle) })
}

// performDelete is the direct-call seam (tests drive the
// recycle/fallback paths without a dialog): it captures the current
func (a *App) performDelete(rel string, isDir, isLocal bool) {
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	if isDir && a.watcher != nil {
		a.watcher.unwatchSubtree(rel)
	}
	a.performDeleteCaptured(t, a.activeBundle, rel, isDir, isLocal, isLocal)
}

// performDeleteCaptured is performDelete's execution half against
// project switch it must not touch the new project's tree/git.
func (a *App) performDeleteCaptured(t transport.Transport, bundle *projectBundle, rel string, isDir, isLocal, canRecycle bool) {
	var err error
	var note string
	if t == nil {
		err = fmt.Errorf("no project transport")
	} else if canRecycle {
		if rerr := recycleBin(t.RelToAbs(rel), isDir); rerr != nil {
			if rmErr := t.Remove(rel); rmErr != nil {
				err = rmErr
			} else {
				note = fmt.Sprintf("Could not move to the Recycle Bin (%v); deleted permanently instead.", rerr)
			}
		}
	} else {
		err = t.Remove(rel)
	}
	a.postRun(func() {
		if !a.bundleIsActive(bundle) {
			return
		}
		if err != nil {
			a.toastMsg("delete: " + err.Error())
			return
		}
		if note != "" {
			a.toastMsg(note)
		}
		a.invalidateTree()
		a.refreshGitSoon()
	})
}

// recycleBin moves abs (a local absolute path) to the Windows Recycle
var recycleBin = func(abs string, isDir bool) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("recycle bin is Windows-only")
	}
	const script = `Add-Type -AssemblyName Microsoft.VisualBasic; ` +
		`if ($env:VSGO_DELETE_ISDIR -eq '1') { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($env:VSGO_DELETE_PATH, [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs, [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin) } ` +
		`else { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($env:VSGO_DELETE_PATH, [Microsoft.VisualBasic.FileIO.UIOption]::OnlyErrorDialogs, [Microsoft.VisualBasic.FileIO.RecycleOption]::SendToRecycleBin) }`
	dirFlag := "0"
	if isDir {
		dirFlag = "1"
	}
	cmd := procutil.NoWindow(exec.CommandContext(context.Background(), "powershell",
		"-NoProfile", "-NonInteractive", "-Command", script))
	cmd.Env = append(os.Environ(),
		"VSGO_DELETE_PATH="+abs,
		"VSGO_DELETE_ISDIR="+dirFlag,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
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
}

// promptPanel is the inline input row under the tab bar (the rename
// panel's sibling, for file operations).
func (a *App) promptPanel() {
	ui.Row().Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Text(func() string { return a.promptTitle.Get() + ":" }).Style(s.FontSize(13), s.TextColor(colChromeText))
		input := ui.TextInput(a.promptInput)
		input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		input.Focus()
		input.OnSubmit(func() { a.submitPrompt() })
		input.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.cancelPrompt()
				return true
			}
			return false
		})
		ui.Button("OK").Style(styleBoxButton).OnClick(func() { a.submitPrompt() })
		ui.Button("Cancel").Style(styleBoxButton).OnClick(func() { a.cancelPrompt() })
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

// saveAsFor is saveAs for an explicit doc (the save-conflict
// dialog's Save As branch names its doc, which during Save All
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
			a.toastMsg("Save As target must be inside the project")
			return
		}
		a.saveAsToDoc(d, rel)
		return
	}
	a.openPrompt("Save As", initialRel, func(s string) {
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
	p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "Save As", DefaultPath: initialAbs})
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
		a.toastMsg("Save As target must be inside the project")
		return
	}
	if target == d.Rel {
		a.pinEditedPreview(d)
		a.saveDocMode(d, true)
		return
	}
	if _, err := a.proj.T.Stat(target); err == nil {
		if !a.confirmCloseRemote(fmt.Sprintf("Overwrite %s?", target), "Overwrite") {
			return
		}
	}
	if p := path.Dir(target); p != "." {
		if err := a.proj.T.MkdirAll(p); err != nil {
			a.toastMsg(err.Error())
			return
		}
	}
	oldRel := d.Rel
	oldURI := d.URI()
	if err := a.bufs.SaveAs(d, target); err != nil {
		a.toastMsg(err.Error())
		return
	}
	delete(a.langOverrides, oldRel)
	d.SetLangOverride("")
	d.Buffer.SetLanguage(editor.LanguageFor(target))
	if a.lspm != nil {
		a.lspm.Untrack(oldURI)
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
