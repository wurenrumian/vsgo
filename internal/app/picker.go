package app

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
)

// pickItem is one picker row: a file, or an LSP location.
type pickItem struct {
	ID    string
	Title string
	Sub   string
	Rel   string // files mode
	Loc   *lsp.Location
}

// openFilesPicker loads candidates (git ls-files, else a walk) in the
// background and opens the picker.
func (a *App) openFilesPicker() {
	if a.proj == nil {
		return
	}
	a.pickerMode.Set("files")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.focusPickerInput()
	proj, git := a.proj, a.git
	go func() {
		files, ok := git.FileList(context.Background())
		if !ok {
			files = proj.WalkAll()
		}
		a.postRun(func() {
			a.fileCands = files
			a.fileCandsVer.Update(func(v int) int { return v + 1 })
		})
	}()
}

// openLocationsPicker shows definition/reference results.
func (a *App) openLocationsPicker(locs []lsp.Location) {
	items := make([]pickItem, 0, len(locs))
	for i := range locs {
		loc := locs[i]
		rel, ok := a.proj.T.URIToRel(loc.URI)
		title := loc.URI
		if ok {
			title = fmt.Sprintf("%s:%d", rel, loc.Line+1)
		}
		items = append(items, pickItem{
			ID:    fmt.Sprintf("loc-%d-%s-%d-%d", i, loc.URI, loc.Line, loc.Character),
			Title: title,
			Sub:   "",
			Rel:   rel,
			Loc:   &loc,
		})
	}
	a.locItems = items
	a.pickerMode.Set("locations")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.focusPickerInput()
}

func (a *App) focusPickerInput() {
	if a.pickerInputEl.Valid() {
		a.pickerInputEl.Focus()
	}
}

func (a *App) closePicker() {
	a.pickerOpen.Set(false)
	if a.editorEl.Valid() {
		a.editorEl.Focus()
	}
}

func (a *App) choosePick(it pickItem) {
	a.pickerOpen.Set(false)
	if it.Loc != nil {
		a.jumpToLocation(*it.Loc)
		return
	}
	if it.Rel != "" {
		a.openRel(it.Rel, nil, false)
	}
}

// (Picker rows are derived by the pickerItems memo in New.)

func filterPickItems(all []pickItem, query string) []pickItem {
	if strings.TrimSpace(query) == "" {
		out := make([]pickItem, len(all))
		copy(out, all)
		return out
	}
	type scored struct {
		it    pickItem
		score int
	}
	var hits []scored
	for _, it := range all {
		if sc, ok := fuzzyScore(it.Title, query); ok {
			hits = append(hits, scored{it, sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]pickItem, len(hits))
	for i, h := range hits {
		out[i] = h.it
	}
	return out
}

// fuzzyScore scores query as a case-insensitive subsequence of text:
// matches at the start, after separators/camel bumps, and consecutive
// matches score higher. Mirrors the editor's completion ranking spirit.
func fuzzyScore(text, query string) (int, bool) {
	tr := []rune(text)
	qr := []rune(query)
	if len(qr) == 0 {
		return 0, true
	}
	score := 0
	ti := 0
	prev := -2
	for _, q := range qr {
		ql := unicode.ToLower(q)
		found := false
		for ti < len(tr) {
			c := tr[ti]
			if unicode.ToLower(c) == ql {
				pts := 1
				switch {
				case ti == 0:
					pts += 8
				case ti == prev+1:
					pts += 5
				case isBoundary(tr[ti-1], c):
					pts += 4
				}
				if c == q {
					pts++
				}
				score += pts*16 - ti
				prev = ti
				ti++
				found = true
				break
			}
			ti++
		}
		if !found {
			return 0, false
		}
	}
	score -= len(tr) - len(qr)
	return score, true
}

func isBoundary(prev, c rune) bool {
	if prev == '/' || prev == '\\' || prev == '_' || prev == '-' || prev == '.' || prev == ' ' {
		return true
	}
	return unicode.IsUpper(c) && unicode.IsLower(prev)
}

// pickerPanel renders the quick-pick as a centered floating card
// under the tab bar (VS Code's quick input), not a full-width strip.
// It is absolutely positioned (see mainArea, where it renders last):
// an overlay in the framework's absolute layer, so opening it does
// not take layout space or squeeze the editor down (user complaint).
// Top 36 = the tab bar's height; the wrapper's top padding then
// places the card 14px below it.
func (a *App) pickerPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(50),
		s.Padding(14, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(620), s.Height(340), s.Padding(10), s.Gap(6), s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).Children(func() {
			search := ui.SearchField(a.pickerQuery).Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			search.Ref(&a.pickerInputEl)
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closePicker()
					return true
				case ui.KeyEnter:
					if items := a.pickerItems.Peek(); len(items) > 0 {
						a.choosePick(items[0])
						return true
					}
				}
				return false
			})
			list := ui.List(a.pickerItems,
				func(it pickItem) string { return it.ID },
				func(it pickItem, r ui.ListRow) {
					ui.Row().Style(s.Gap(8), s.Padding(0, 8)).Children(func() {
						ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true))
						if it.Sub != "" {
							ui.Text(it.Sub).Style(mutedText, s.SingleLine(true))
						}
					})
				})
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				SelectionColor(colSelection).
				RowHeight(24).
				RowLabel(func(it pickItem) string { return it.Title }).
				OnActivate(func(it pickItem) { a.choosePick(it) })
		})
	})
}

var _ = path.Base
var _ editor.Pos
