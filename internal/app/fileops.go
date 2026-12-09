package app

import (
	"fmt"
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

func (a *App) promptNewFile(dir string) {
	a.openPrompt("New File", "", func(name string) {
		if name == "" {
			return
		}
		rel, err := joinRel(dir, name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		if _, err := a.proj.T.Stat(rel); err == nil {
			a.toastMsg(rel + " already exists")
			return
		}
		if p := path.Dir(rel); p != "." {
			if err := a.proj.T.MkdirAll(p); err != nil {
				a.toastMsg(err.Error())
				return
			}
		}
		if err := a.proj.T.Write(rel, []byte{}); err != nil {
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
	a.openPrompt("New Folder", "", func(name string) {
		if name == "" {
			return
		}
		rel, err := joinRel(dir, name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		if err := a.proj.T.MkdirAll(rel); err != nil {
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
		if name == "" || name == n.Name {
			return
		}
		newRel, err := joinRel(path.Dir(n.Rel), name)
		if err != nil {
			a.toastMsg(err.Error())
			return
		}
		// Open documents under the old path gate the rename: a clean
		// file is closed (reopened at the new path), a dirty one or
		// files inside a renamed folder must be dealt with first.
		wasOpen := false
		if a.bufs != nil {
			for _, d := range a.bufs.Docs() {
				if d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/") {
					if d.Buffer.Modified() {
						a.toastMsg("Save the file before renaming it.")
						return
					}
					if n.IsDir {
						a.toastMsg("Close files inside the folder before renaming it.")
						return
					}
					wasOpen = true
				}
			}
		}
		if wasOpen {
			a.closeDocNow(n.Rel)
		}
		if err := a.proj.T.Rename(n.Rel, newRel); err != nil {
			a.toastMsg("rename: " + err.Error())
			return
		}
		a.invalidateTree()
		if p := path.Dir(newRel); p != "." {
			a.treeOpen.Add(p)
		}
		a.saveSessionSoon()
		if wasOpen {
			a.openRel(newRel, nil, false)
		}
	})
}

func (a *App) deleteNode(n workspace.Node) {
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if (d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/")) && d.Buffer.Modified() {
				a.toastMsg("Save or close the file first.")
				return
			}
		}
	}
	if !confirmAction(a, fmt.Sprintf("Delete %s?", n.Rel), "Delete") {
		return
	}
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			if d.Rel == n.Rel || strings.HasPrefix(d.Rel, n.Rel+"/") {
				a.closeDocNow(d.Rel)
			}
		}
	}
	t := a.proj.T
	rel := n.Rel
	go func() {
		err := t.Remove(rel)
		a.postRun(func() {
			if err != nil {
				a.toastMsg("delete: " + err.Error())
				return
			}
			a.invalidateTree()
			a.refreshGitSoon()
		})
	}()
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
