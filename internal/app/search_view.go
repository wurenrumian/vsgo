package app

import (
	"context"
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
)

// searchState is the Search view's state (T-0064①): query/options,
// results and its selection, the request generation that drops
// stale results, the debounce timer, and the results-list fold
// state. Constructed once in New alongside the signal literals it
// replaced on App.
type searchState struct {
	query     *ui.Signal[string]
	results   *ui.Signal[[]searchHit]
	sel       *ui.Signal[string]
	ran       *ui.Signal[bool]
	running   *ui.Signal[bool]
	matchCase *ui.Signal[bool]
	word      *ui.Signal[bool]
	regex     *ui.Signal[bool]
	replace   *ui.Signal[string]
	// gen bumps on every scheduled/new search; a result whose
	// generation is no longer current is dropped.
	gen int
	// include/exclude glob filters (comma-separated, rg -g semantics).
	include *ui.Signal[string]
	exclude *ui.Signal[string]
	capped  *ui.Signal[bool]
	timer   *bg.Timer
	focus   bool // plain: consume on next searchView build
	inputEl ui.Element
	// listEl is the results list, focused by Down from the query.
	listEl    ui.Element
	collapsed map[string]bool
	// cancel cancels the in-flight rg subprocess (runSearch); set on
	// the UI thread, called from the UI thread when superseded.
	cancel   context.CancelFunc
	foldVer  *ui.Signal[int]
	rowsMemo *ui.Memo[[]searchRow]
}

// searchView is the VS Code Search panel: query box + result list.
func (a *App) searchView() {
	ui.Column().Style(fill, s.Padding(8), s.Gap(8)).Children(func() {
		ui.Text("SEARCH").Style(sectionHead)
		q := ui.SearchField(a.search.query)
		q.Ref(&a.search.inputEl)
		q.OnSubmit(func() { a.RunSearch() })
		// Down moves into the results (first match), Up to the last;
		// the list then owns the arrows, Enter and Esc.
		q.OnKey(func(k ui.KeyEvent) bool {
			switch {
			case k.Mods != 0:
			case k.Key == ui.KeyDown:
				a.focusSearchResults(false)
				return true
			case k.Key == ui.KeyUp:
				a.focusSearchResults(true)
				return true
			}
			return false
		})
		q.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		if a.search.focus {
			a.search.focus = false
			q.Focus()
		}
		// Options row (classic VS Code toggles) + state.
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			a.searchToggle("Aa", a.search.matchCase, "Match Case")
			a.searchToggle("ab", a.search.word, "Whole Word")
			a.searchToggle(".*", a.search.regex, "Regex (search: rg/PCRE, replace: RE2; $1/${name} expand)")
			ui.Text(func() string {
				if a.search.running.Get() {
					return "Searching…"
				}
				hits := a.search.results.Get()
				if len(hits) == 0 {
					if a.search.ran.Get() {
						return "No results found"
					}
					return ""
				}
				files := map[string]bool{}
				for _, h := range hits {
					files[h.Rel] = true
				}
				n := fmt.Sprint(len(hits))
				if a.search.capped.Get() {
					n += "+"
				}
				if len(files) == 1 {
					return fmt.Sprintf("%s results in 1 file", n)
				}
				return fmt.Sprintf("%s results in %d files", n, len(files))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
		// Include/exclude globs (rg -g semantics, comma-separated).
		ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
			inc := ui.TextInput(a.search.include)
			inc.Placeholder("files to include")
			inc.OnSubmit(func() { a.RunSearch() })
			inc.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			exc := ui.TextInput(a.search.exclude)
			exc.Placeholder("files to exclude")
			exc.OnSubmit(func() { a.RunSearch() })
			exc.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		})
		// Replace row (literal, or regex with $1/${name} expansion).
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			rep := ui.TextInput(a.search.replace)
			rep.Placeholder("Replace…")
			rep.Style(s.Grow(1), s.MinWidth(0), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			rep.OnSubmit(func() { a.ReplaceAllInSearch() })
			ui.Button("Replace All").Style(styleBoxButton, s.Height(26)).Tooltip("Replace all matches; regex mode uses RE2 syntax and expands $1/${name}").OnClick(func() { a.ReplaceAllInSearch() })
		})
		list := ui.List(a.search.rowsMemo,
			func(row searchRow) string { return row.ID },
			func(row searchRow, r ui.ListRow) {
				// Re-click of the already-selected row (T-0073): same
				// entry the Select watch performs on a change —
				// header folds, result previews at its line.
				a.armRowReclick(r.Element(), func() string {
					if row.Header {
						return ""
					}
					return row.Rel
				}, func() bool { return a.search.sel.Peek() == row.ID }, func() {
					if row.Header {
						a.search.collapsed[row.Rel] = !a.search.collapsed[row.Rel]
						a.search.foldVer.Update(func(v int) int { return v + 1 })
						return
					}
					pos := editor.Pos{Line: row.Line - 1, Col: 0}
					a.openPreviewRel(row.Rel, &pos)
				})
				if row.Header {
					ui.Row().Style(s.Gap(6), s.Padding(0, 8), s.Align(s.Center)).Children(func() {
						if a.search.collapsed[row.Rel] {
							ui.Box().Style(s.Width(14), s.Height(14))
						} else {
							ui.Icon(iconChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(colChromeMuted))
						}
						ui.Text(filepath.Base(row.Rel)).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
						if dir := filepath.Dir(filepath.FromSlash(row.Rel)); dir != "." {
							ui.Text(filepath.ToSlash(dir)).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						}
						ui.Text(fmt.Sprint(row.Count)).Style(s.FontSize(11), s.TextColor(colChromeMuted))
						// Unsaved-buffer marker: this group's matches came
						// from the editor's memory, not the file on disk.
						if row.Dirty {
							ui.Text("•").Style(s.FontSize(11), s.TextColor(colChromeMuted)).
								Tooltip("Unsaved buffer: matches from editor memory")
						}
						a.searchFileReplaceButton(row.Rel)
					})
					return
				}
				ui.Row().Style(s.Gap(6), s.Padding(0, 8, 0, 28)).Children(func() {
					ui.Text(fmt.Sprint(row.Line)).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
					if pre, hit, post := splitHighlight(row.Text, row.Col, row.Len); hit != "" {
						if pre != "" {
							ui.Text(pre).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
						}
						ui.Text(hit).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.SingleLine(true))
						if post != "" {
							ui.Text(post).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						}
					} else {
						ui.Text(row.Text).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					}
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.search.sel).
			SelectionColor(colSelection).
			RowHeight(22).
			RowLabel(func(row searchRow) string { return row.Rel }).
			OnActivate(func(row searchRow) { a.activateSearchRow(row) })
		a.search.listEl = list.Element
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.focusSearchQuery()
				return true
			}
			return false
		})
		ui.Show(func() bool {
			return a.search.capped.Get()
		}, func() {
			ui.Text(fmt.Sprintf("Showing the first %d matches. Narrow the search or add include/exclude filters.", searchMaxHits)).
				Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
		})
		ui.Show(func() bool {
			return a.search.query.Get() == "" && !a.search.ran.Get()
		}, func() {
			ui.Text("Type to search the project. Results appear as you type.").Style(mutedText, s.Padding(0, 4))
		})
	})
}

// activateSearchRow opens one result row (or folds a file group).
func (a *App) activateSearchRow(row searchRow) {
	if row.Header {
		a.search.collapsed[row.Rel] = !a.search.collapsed[row.Rel]
		a.search.foldVer.Update(func(v int) int { return v + 1 })
		return
	}
	pos := editor.Pos{Line: row.Line - 1, Col: 0}
	a.openRel(row.Rel, &pos, false)
}

// focusSearchResults moves the selection to the first (last=false) or
// last match row — headers are skipped — and gives the results list
// the keyboard focus. No matches leaves the focus where it is.
func (a *App) focusSearchResults(last bool) {
	rows := a.search.rowsMemo.Peek()
	idx := -1
	for i := range rows {
		j := i
		if last {
			j = len(rows) - 1 - i
		}
		if !rows[j].Header {
			idx = j
			break
		}
	}
	if idx < 0 {
		return
	}
	a.search.sel.Set(rows[idx].ID)
	if a.search.listEl.Valid() {
		a.search.listEl.Focus()
	}
}

// focusSearchQuery returns the keyboard to the search input (Esc in
// the results list).
func (a *App) focusSearchQuery() {
	if a.search.inputEl.Valid() {
		a.search.inputEl.Focus()
	}
}

// stateHoverColor is the hover fill for a build-time-selected row
// (the settings rail's selected category, T-0043): an
// unconditional chrome hover would paint the selected row the same
// grey an unselected row shows on hover. Signal-driven toggles
// use s.Checked instead (state attributes are constants and a
// plain signal read here would be untracked); this helper serves
// the plain-bool case.
func stateHoverColor(on bool, onHover s.Color) s.Color {
	if on {
		return onHover
	}
	return colChromeHover
}

// searchToggle is one Aa/ab/.* option toggle button; active shows
// the accent, and toggling re-runs the search.
func (a *App) searchToggle(label string, sig *ui.Signal[bool], tip string) ui.Element {
	return ui.Button(label).Style(
		s.Height(24), s.Width(32), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.FontSize(12), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if sig.Get() {
				return s.Palette.Accent
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if sig.Get() {
				return s.Palette.AccentText
			}
			return colChromeMuted
		}),
		s.Hover(s.Background(colChromeHover)),
		// Checked merges over Hover, so hovering an ON toggle
		// keeps the accent instead of greying to the OFF hover
		// shade (T-0043).
		s.Checked(s.Background(s.Palette.Accent)),
	).Checked(func() bool { return sig.Get() }).Tooltip(tip).OnClick(func() {
		sig.Set(!sig.Peek())
		a.scheduleSearch()
	})
}
