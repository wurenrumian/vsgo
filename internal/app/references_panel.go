package app

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
)

// refItem is one location row in the non-modal bottom References panel.
type refItem struct {
	ID      string
	Rel     string // project-relative path, or abs path if external
	Dir     string
	Base    string
	Line    int // 1-based
	Col     int // 1-based
	Snippet string
	Loc     lsp.Location
}

type refsPanelState struct {
	showRefs  *ui.Signal[bool]
	refsTitle *ui.Signal[string]
	refsItems *ui.Signal[[]refItem]
	refsSel   *ui.Signal[string]
	refsGen   bg.Gen
}

func (a *App) toggleReferencesPanel() {
	if a.showRefs == nil {
		return
	}
	if a.showRefs.Peek() && a.activeBottomTabPeek() != "references" {
		a.setBottomTab("references")
		return
	}
	next := !a.showRefs.Peek()
	a.showRefs.Set(next)
	if next {
		a.setBottomTab("references")
	}
}

// openReferencesPanel populates the bottom References panel with locs,
// filling source-line snippets from open buffers immediately and closed
// files asynchronously off the UI thread.
func (a *App) openReferencesPanel(locs []lsp.Location, title string) {
	if a.showRefs == nil || a.refsItems == nil {
		a.openReferencesPicker(locs)
		return
	}
	items := make([]refItem, 0, len(locs))
	needDisk := map[string]string{} // rel -> rel (project files not open)
	for i, loc := range locs {
		rel := loc.URI
		isProject := false
		if a.proj != nil {
			if r, ok := a.proj.T.URIToRel(loc.URI); ok {
				rel = r
				isProject = true
			} else if abs, ok := a.proj.T.AbsFromURI(loc.URI); ok {
				rel = filepath.ToSlash(abs)
			}
		}
		line1 := loc.Line + 1
		col1 := loc.Character + 1
		dir := path.Dir(rel)
		if dir == "." || dir == "/" {
			dir = ""
		}
		snip := ""
		if isProject && a.bufs != nil {
			if d, ok := a.bufs.Get(rel); ok && d.Buffer != nil && loc.Line >= 0 && loc.Line < d.Buffer.LineCount() {
				snip = strings.TrimSpace(d.Buffer.Line(loc.Line))
			} else {
				needDisk[rel] = rel
			}
		}
		items = append(items, refItem{
			ID:      fmt.Sprintf("ref:%d:%s:%d:%d", i, rel, line1, col1),
			Rel:     rel,
			Dir:     dir,
			Base:    path.Base(rel),
			Line:    line1,
			Col:     col1,
			Snippet: snip,
			Loc:     loc,
		})
	}
	if title == "" {
		title = locales.ReferencesTitleCount(fmt.Sprint(len(items)))
	} else {
		title = fmt.Sprintf("%s (%d)", title, len(items))
	}
	a.refsTitle.Set(title)
	a.refsItems.Set(items)
	if len(items) > 0 {
		a.refsSel.Set(items[0].ID)
	} else {
		a.refsSel.Set("")
	}
	a.showRefs.Set(true)
	a.setBottomTab("references")

	if len(needDisk) == 0 || a.proj == nil {
		return
	}
	tk := a.refsGen.Next()
	bundle := a.activeBundle
	t := a.proj.T
	ctx := a.gitCtx()
	rels := make([]string, 0, len(needDisk))
	for r := range needDisk {
		rels = append(rels, r)
	}
	bg.Go(func() {
		fileLines := make(map[string][]string, len(rels))
		for _, r := range rels {
			if ctx.Err() != nil {
				return
			}
			data, err := t.Read(ctx, r)
			if err != nil || int64(len(data)) > buffers.MaxOpenSize {
				continue
			}
			text, _, ok := buffers.DecodeText(data)
			if !ok {
				continue
			}
			fileLines[r] = strings.Split(text, "\n")
		}
		if len(fileLines) == 0 {
			return
		}
		a.postRun(func() {
			if !tk.Current() || !a.bundleIsActive(bundle) {
				return
			}
			cur := a.refsItems.Peek()
			updated := make([]refItem, len(cur))
			copy(updated, cur)
			changed := false
			for i := range updated {
				if updated[i].Snippet != "" {
					continue
				}
				lines, ok := fileLines[updated[i].Rel]
				idx := updated[i].Line - 1
				if ok && idx >= 0 && idx < len(lines) {
					updated[i].Snippet = strings.TrimSpace(lines[idx])
					changed = true
				}
			}
			if changed {
				a.refsItems.Set(updated)
			}
		})
	})
}

func (a *App) referencesPanel() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(colSidebarBG),
		s.Radius(radiusCard), s.Overflow(s.Clip), stylePanelFadeMotion).Role(ui.RoleRegion).Label(locales.ReferencesTitle()).
		OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.showRefs.Set(false)
				return true
			}
			return false
		}).Children(func() {
		ui.Row().Style(s.Height(28), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if t := a.refsTitle.Get(); t != "" {
					return t
				}
				return locales.PanelReferences()
			}).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(colChromeText)).ContentTransition(motionContentFade)
			ui.Box().Style(s.Grow(1))
			ui.Button(locales.ReferencesClear()).Style(s.Height(20), s.Padding(0, 6), s.Radius(radiusControl),
				s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(11), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), ui.Animate(motionMicro)).
				FocusRing(false).OnClick(func() {
				a.refsItems.Set(nil)
				a.refsTitle.Set(locales.ReferencesTitle())
				a.refsSel.Set("")
			})
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer), ui.Animate(motionMicro)).
				FocusRing(false).Label(locales.ReferencesClose()).Tooltip(locales.MenuClose()).
				OnClick(func() { a.showRefs.Set(false) })
		})
		ui.Show(func() bool { return len(a.refsItems.Get()) == 0 }, func() {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(locales.PanelNoReferences()).Style(mutedText)
			})
		})
		ui.Show(func() bool { return len(a.refsItems.Get()) > 0 }, func() {
			list := ui.List(func() []refItem { return a.refsItems.Get() },
				func(it refItem) string { return it.ID },
				func(it refItem, r ui.ListRow) {
					ui.Row().Style(s.Width(s.Fill), s.Height(a.listRowHeight(24)), s.Padding(0, 12), s.Gap(8), s.Align(s.Center)).
						OnClick(func() {
							a.refsSel.Set(it.ID)
							a.jumpToLocation(it.Loc)
						}).Children(func() {
						ui.Text(fmt.Sprintf("%s:%d", it.Base, it.Line)).Style(
							s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colChromeText),
							s.SingleLine(true), s.NoShrink(true))
						if it.Dir != "" {
							ui.Text(it.Dir).Style(
								s.FontSize(11), s.TextColor(colChromeMuted),
								s.SingleLine(true), s.NoShrink(true))
						}
						ui.Text(it.Snippet).Style(
							s.Font("monospace"), s.FontSize(12), s.TextColor(colChromeMuted),
							s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					})
				})
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				Select(a.refsSel).
				SelectionColor(colSelection).
				RowHeight(a.listRowHeight(24)).
				MoveAnimation(motionListMove).
				RowLabel(func(it refItem) string { return fmt.Sprintf("%s:%d %s", it.Rel, it.Line, it.Snippet) }).
				OnActivate(func(it refItem) { a.jumpToLocation(it.Loc) })
		})
	})
}
