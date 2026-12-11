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
// (classic VS Code Explorer menu, minus the parts we have no backend
// for): open, copy paths, create, rename, delete.
func (a *App) fileContextMenu(m *ui.Menu, n workspace.Node) {
	if !n.IsDir {
		m.Item("Open").OnClick(func() { a.openRel(n.Rel, nil, false) })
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
		m.Item("Rename…").OnClick(func() { a.promptRename(n) })
		m.Item("Delete").OnClick(func() { a.deleteNode(n) })
	}
}

func (a *App) copyText(text string) {
	ui.Current().Clipboard().SetText(text)
	a.toastMsg("Copied")
}

// invalidateTree drops cached listings and re-renders the tree.
func (a *App) invalidateTree() {
	if a.proj != nil {
		a.proj.Invalidate()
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
// project root when nothing (or a vanished node) is selected.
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
		// Remote transports run Stat/MkdirAll/Write off the UI
		// thread (SSH SFTP round trips); local stays synchronous.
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

func (a *App) promptRename(n workspace.Node) {
	a.openPrompt("Rename", n.Name, func(name string) {
		if name == "" || name == n.Name || a.proj == nil || a.proj.T == nil {
			return
		}
		newRel, err := joinRel(path.Dir(n.Rel), name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		// Open documents under the old path gate the rename: only a
		// dirty doc refuses. Clean docs (the file itself, or any
		// inside a renamed folder) close before the rename and
		// reopen at their new paths afterwards.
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
		// Windows: fsnotify holds an open handle on every watched
		// dir — release the subtree watch before the OS rename, or
		// it fails with Access is denied.
		if a.watcher != nil {
			a.watcher.unwatchSubtree(n.Rel)
		}
		t, bundle := a.proj.T, a.activeBundle
		applyRename := func() {
			a.invalidateTree()
			if p := path.Dir(newRel); p != "." {
				a.treeOpen.Add(p)
			}
			a.saveSessionSoon()
			// Reopen the formerly-active doc last so it ends active.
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
	})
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
	// in the background, and the user may switch projects before it
	// lands — reading a.proj there would target the new project.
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
	// Windows: release watched-dir handles under the node before
	// the background remove/recycle, or it fails Access is denied.
	if bundle != nil && bundle.watcher != nil {
		bundle.watcher.unwatchSubtree(n.Rel)
	} else if a.watcher != nil {
		a.watcher.unwatchSubtree(n.Rel)
	}
	bg.Go(func() { a.performDeleteCaptured(t, bundle, n.Rel, n.IsDir, isLocal, canRecycle) })
}

// performDelete is the direct-call seam (tests drive the
// recycle/fallback paths without a dialog): it captures the current
// transport/bundle and attempts the recycle path for local projects
// (recycleBin itself reports Windows-only and the fallback toasts).
// Production deletes go through deleteNode -> performDeleteCaptured.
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
// captured transport/bundle. canRecycle decides the recycle attempt:
// false (remote, or non-Windows local) deletes permanently — the
// confirmation already said so. postRun is bundle-guarded: after a
// project switch it must not touch the new project's tree/git.
// Watch handles are released on the UI thread before bg.Go spawns
// this function, so it never reads App fields off the UI thread.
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
// Bin via PowerShell + Microsoft.VisualBasic.FileIO. The path travels
// in an environment variable, never in the script text, so quotes or
// metacharacters in file names cannot inject into the shell. A test
// seam: tests stub it to exercise the permanent-delete fallback.
// Non-Windows returns an error and the caller falls back.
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

// --- generic prompt panel (new file/folder, rename) ---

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

// saveAs (workbench.action.files.saveAs, T-0040) picks a target and
// redirects the active doc to it via saveAsTo. Local projects use
// the framework's native save dialog (mygo.Dialog.Save — it exists
// and takes a DefaultPath); remote projects cannot: a native
// dialog picks a path on this machine, not the hosting one, so
// they reuse the in-app prompt panel seeded with the current rel.
// External and image/binary docs are a no-op.
func (a *App) saveAs() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.saveAsFor(d)
}

// saveAsFor is saveAs for an explicit doc (the save-conflict
// dialog's Save As branch names its doc, which during Save All
// need not be the active one). Local projects use the native
// dialog; remote ones the prompt panel carrying the captured doc.
// External and image/binary docs are a no-op.
func (a *App) saveAsFor(d *buffers.Doc) {
	if d == nil || d.External() || d.IsImage || d.IsBinary || a.proj == nil || a.proj.T == nil {
		return
	}
	if _, isLocal := a.proj.T.(*transport.Local); isLocal {
		chosen, ok := a.pickSaveAs(a.proj.T.RelToAbs(d.Rel))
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
	a.openPrompt("Save As", d.Rel, func(s string) {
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
// target — under the doc's existing encoding/BOM/EOL, through the
// Transport, so local and remote behave alike — and redirects the
// doc: buffers.SaveAs re-keys it in place (old path on disk
// untouched), the language override dies with the old rel and the
// syntax is re-judged from the new suffix, and LSP re-tracks under
// the new URI (didClose old / didOpen new, the setLanguageOverride
// sequence). Targets escaping the project root are refused;
// destinations outside the project are deliberately unsupported
// this wave. An existing different target needs the overwrite
// confirm (confirmDialog seam); refusing it changes nothing.
func (a *App) saveAsTo(target string) {
	a.saveAsToDoc(a.activeDoc(), target)
}

// saveAsToDoc is saveAsTo for an explicit doc.
func (a *App) saveAsToDoc(d *buffers.Doc, target string) {
	if d == nil || d.External() || d.IsImage || d.IsBinary || a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return
	}
	target, err := transport.CleanRel(strings.ReplaceAll(strings.TrimSpace(target), "\\", "/"))
	if err != nil || target == "." {
		a.toastMsg("Save As target must be inside the project")
		return
	}
	if target == d.Rel {
		// T-0071 rule 7: Save As is an explicit action — even a
		// same-name landing pins a preview tab.
		a.pinEditedPreview(d)
		// Forced: an explicit Save As onto the same name (incl.
		// the save-conflict dialog's Save As branch landing
		// back here) is already the user's write decision for
		// this path — re-running the guard would re-dialog.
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
	// T-0071 rule 7 (定版): the Save As landing is pinned. The
	// preview slot is cleared, not transferred to the new rel — a
	// transfer would keep the explicitly-saved doc replaceable by
	// the next single-click, which is exactly what pinning avoids.
	d.Transient = false
	if a.previewRel == oldRel {
		a.previewRel = ""
	}
	// The doc changed rel: its Markdown preview tab (keyed by the
	// old rel) dies with the old name, panes fall back to editors.
	a.closeMarkdownPreviewTab(oldRel)
	if a.pane2Rel.Peek() == oldRel {
		a.pane2Rel.Set(target)
	}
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
