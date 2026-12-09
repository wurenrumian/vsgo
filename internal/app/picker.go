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

// pickItem is one picker row: a file, an LSP location, or a
// command (commands mode). CmdID/Keybinding/Search serve commands;
// Search, when set, joins Title as fallback fuzzy text.
type pickItem struct {
	ID         string
	Title      string
	Sub        string
	Rel        string // files mode
	Loc        *lsp.Location
	CmdID      string // commands mode: registry ID to run
	Keybinding string // commands mode: right-aligned hint, e.g. "Ctrl+Shift+F"
	Search     string // extra fuzzy text (category, ID)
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
	a.resetPickerSelection()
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
	a.resetPickerSelection()
	a.focusPickerInput()
}

// openCommandsPicker shows the command palette (Ctrl+Shift+P, or
// ">" typed in the files picker): the registry as pickable rows.
func (a *App) openCommandsPicker() {
	a.pickerMode.Set("commands")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}

// pickerModeAndQuery resolves the effective mode: in files mode a
// query starting with ">" means commands (the ">" is stripped for
// filtering; the View watch also switches the mode and strips the
// signal itself, this covers the interim).
func pickerModeAndQuery(mode, query string) (string, string) {
	if mode == "files" && strings.HasPrefix(query, ">") {
		return "commands", query[1:]
	}
	return mode, query
}

// pickerEffectiveMode is pickerModeAndQuery's mode for bindings that
// read the picker signals.
func (a *App) pickerEffectiveMode() string {
	mode, _ := pickerModeAndQuery(a.pickerMode.Get(), a.pickerQuery.Get())
	return mode
}

// resetPickerSelection chooses the first current item (or none).
// Called on open and whenever the query/mode/candidates change, so
// the first row is the default selection, VS Code style.
func (a *App) resetPickerSelection() {
	items := a.pickerItems.Peek()
	if len(items) == 0 {
		a.pickerSel.Set("")
		return
	}
	a.pickerSel.Set(items[0].ID)
}

// pickerSelectedIndex is the index of the chosen row: the matching
// pickerSel ID, else 0 (first row) when there is none.
func (a *App) pickerSelectedIndex(items []pickItem) int {
	if len(items) == 0 {
		return -1
	}
	id := a.pickerSel.Peek()
	for i, it := range items {
		if it.ID == id {
			return i
		}
	}
	return 0
}

// stepPicker moves the choice by delta rows (arrows ±1, pages ±10),
// clamped to the list, and records the chosen row's ID.
func (a *App) stepPicker(delta int) {
	items := a.pickerItems.Peek()
	if len(items) == 0 {
		return
	}
	i := a.pickerSelectedIndex(items) + delta
	if i < 0 {
		i = 0
	}
	if i > len(items)-1 {
		i = len(items) - 1
	}
	a.pickerSel.Set(items[i].ID)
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
	if it.CmdID != "" {
		// Close (refocusing the editor) before running: the command
		// may itself open a picker, e.g. Quick Open.
		a.closePicker()
		a.runCommandByID(it.CmdID)
		return
	}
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
		} else if it.Search != "" {
			if sc, ok := fuzzyScore(it.Search, query); ok {
				hits = append(hits, scored{it, sc})
			}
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
			searchField := ui.SearchField(a.pickerQuery)
			searchField.Placeholder(func() string {
				switch a.pickerEffectiveMode() {
				case "commands":
					return "> Type a command"
				case "locations":
					return "Filter results"
				default:
					return "Search files by name"
				}
			})
			search := searchField.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			search.Ref(&a.pickerInputEl)
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				switch k.Key {
				case ui.KeyEscape:
					a.closePicker()
					return true
				case ui.KeyEnter:
					if items := a.pickerItems.Peek(); len(items) > 0 {
						a.choosePick(items[a.pickerSelectedIndex(items)])
						return true
					}
				case ui.KeyDown:
					if k.Mods == 0 {
						a.stepPicker(1)
						return true
					}
				case ui.KeyUp:
					if k.Mods == 0 {
						a.stepPicker(-1)
						return true
					}
				case ui.KeyPageDown:
					if k.Mods == 0 {
						a.stepPicker(10)
						return true
					}
				case ui.KeyPageUp:
					if k.Mods == 0 {
						a.stepPicker(-10)
						return true
					}
				}
				return false
			})
			ui.Text(func() string {
				return fmt.Sprintf("%d results", len(a.pickerItems.Get()))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Padding(0, 4))
			list := ui.List(a.pickerItems,
				func(it pickItem) string { return it.ID },
				func(it pickItem, r ui.ListRow) {
					ui.Row().Style(s.Gap(8), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
						ui.Text(it.Title).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						if it.Keybinding != "" {
							ui.Text(it.Keybinding).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
						} else if it.Sub != "" {
							ui.Text(it.Sub).Style(mutedText, s.SingleLine(true))
						}
					})
				})
			// Select+KeepFocus: the field keeps keyboard focus and
			// moves the choice with its own keys (above); the list
			// only paints the chosen row (SelectionColor) and takes
			// mouse clicks. This is the framework's palette shape.
			list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
				Select(a.pickerSel).
				SelectionColor(colSelection).
				RowHeight(24).
				RowLabel(func(it pickItem) string { return it.Title }).
				OnActivate(func(it pickItem) { a.choosePick(it) })
			list.KeepFocus()
			ui.Show(func() bool { return len(a.pickerItems.Get()) == 0 }, func() {
				ui.Text(func() string {
					switch a.pickerEffectiveMode() {
					case "commands":
						return "No matching commands"
					case "locations":
						return "No matching results"
					default:
						return "No matching files"
					}
				}).Style(mutedText, s.Padding(0, 10, 0, 4))
			})
		})
	})
}

var _ = path.Base
var _ editor.Pos
