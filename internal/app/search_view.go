package app

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
)

// searchState is the Search view's state: query/options
type searchState struct {
	query             *ui.Signal[string]
	results           *ui.Signal[[]searchHit]
	sel               *ui.Signal[string]
	ran               *ui.Signal[bool]
	running           *ui.Signal[bool]
	matchCase         *ui.Signal[bool]
	word              *ui.Signal[bool]
	regex             *ui.Signal[bool]
	replace           *ui.Signal[string]
	gen               int
	include           *ui.Signal[string]
	exclude           *ui.Signal[string]
	capped            *ui.Signal[bool]
	timer             *bg.Timer
	focus             bool // plain: consume on next searchView build
	focusReplace      bool // plain: focus replace input on next searchView build
	inputEl           ui.Element
	inputField        *ui.TextInputElement
	replaceField      *ui.TextInputElement
	listEl            ui.Element
	collapsed         map[string]bool
	cancel            context.CancelFunc
	replaceRunning    *ui.Signal[bool]
	replaceProgress   *ui.Signal[int]
	errSig            *ui.Signal[string]
	preview           *ui.Signal[replacePreviewPlan]
	previewTimer      *bg.Timer
	previewGen        int
	histIdx           int
	histDraft         string
	histNav           bool
	replaceCancel     context.CancelFunc
	replaceGen        int
	foldVer           *ui.Signal[int]
	rowsMemo          *ui.Memo[[]searchRow]
	headerClickTimer  *bg.Timer
	headerClickRel    string
	headerPressAt     time.Time
	headerPressRel    string
	headerSuppressRel string
	headerSuppressAt  time.Time
}

var searchHeaderDblClickDelay = 220 * time.Millisecond

// searchView is the VS Code Search panel: query box + result list.
func (a *App) searchView() {
	ui.Column().Style(fill, s.Padding(8), s.Gap(8), styleViewSwitchMotion).Role(ui.RoleRegion).Label("Search").Children(func() {
		ui.Text(locales.PanelSearch()).Style(sectionHead)
		a.sidebarOfflineBanner()
		q := ui.SearchField(a.search.query)
		q.Label("Search")
		q.Ref(&a.search.inputEl)
		a.search.inputField = q
		q.OnSubmit(func() { a.RunSearch() })
		q.OnKey(func(k ui.KeyEvent) bool {
			switch {
			case k.Key == ui.KeyEscape && k.Mods == 0:
				if a.searchReplaceRunning().Peek() {
					a.CancelReplaceAll()
					return true
				}
				a.focusActiveEditor()
				return true
			case k.Key == ui.KeyDown && k.Mods == ui.Alt:
				a.focusSearchResults(false)
				return true
			case k.Key == ui.KeyTab && k.Mods == 0:
				a.focusSearchResults(false)
				return true
			case k.Key == ui.KeyDown && k.Mods == 0:
				if a.cycleHistory(false) {
					return true
				}
				a.focusSearchResults(false)
				return true
			case k.Key == ui.KeyUp && k.Mods == 0:
				if a.cycleHistory(true) {
					return true
				}
				a.focusSearchResults(true)
				return true
			}
			return false
		})
		q.Style(s.Width(s.Fill), s.Height(28), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		if a.search.focus {
			a.search.focus = false
			q.Focus()
			if cur := a.search.query.Peek(); cur != "" {
				q.SetTextSelection(0, utf8.RuneCountInString(cur))
			}
		}
		ui.Show(func() bool { return a.search.errSig != nil && a.search.errSig.Get() != "" }, func() {
			ui.Text(func() string { return a.search.errSig.Get() }).
				Style(s.FontSize(12), s.TextColor(colError), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(2), s.Padding(2), s.Radius(radiusControl), s.Background(colButtonHover), s.NoShrink(true)).Children(func() {
				a.searchToggle("Aa", a.search.matchCase, "Match Case")
				a.searchToggle("ab", a.search.word, "Whole Word")
				a.searchToggle(".*", a.search.regex, "Regex (RE2: supports \\d, (?i), groups and classes; no lookaround or backreferences)")
			})
			ui.Text(func() string {
				hits := a.search.results.Get()
				if len(hits) == 0 {
					// Loading/empty/error panes below the list carry these states.
					return ""
				}
				if a.search.running.Get() {
					return "Searching…"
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
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextAlign(s.End)).
				ContentTransition(motionContentNumeric)
			ui.Show(func() bool { return len(a.search.results.Get()) > 0 }, func() {
				allCollapsed := func() bool { return a.allSearchFilesCollapsed() }
				tip := func() string {
					if allCollapsed() {
						return locales.SearchExpandAll()
					}
					return locales.SearchCollapseAll()
				}
				ui.Button("").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
					s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
					s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), ui.Animate(motionMicro)).
					FocusRing(false).Label(tip).Tooltip(tip).
					Children(func() {
						ui.Dynamic(func() {
							ico := iconCollapseAll
							if allCollapsed() {
								ico = iconExpandAll
							}
							ui.Icon(ico).Style(s.Width(14), s.Height(14), s.TextColor(colChromeMuted))
						})
					}).
					OnClick(func() { a.toggleCollapseAllSearchFiles() })
			})
		})
		filterInput := func(sig *ui.Signal[string], placeholder string, stacked bool) {
			in := ui.TextInput(sig)
			in.Placeholder(placeholder)
			in.Label(placeholder)
			in.OnSubmit(func() { a.RunSearch() })
			if stacked {
				in.Style(s.Width(s.Fill), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			} else {
				in.Style(s.Grow(1), s.MinWidth(0), s.Height(24), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			}
		}
		ui.Dynamic(func() {
			if a.windowNarrow() {
				ui.Column().Style(s.Gap(4)).Children(func() {
					filterInput(a.search.include, "files to include", true)
					filterInput(a.search.exclude, "files to exclude", true)
				})
				return
			}
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				filterInput(a.search.include, "files to include", false)
				filterInput(a.search.exclude, "files to exclude", false)
			})
		})
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			rep := ui.TextInput(a.search.replace)
			rep.Placeholder("Replace…")
			rep.Label("Replace…")
			a.search.replaceField = rep
			rep.Style(s.Grow(1), s.MinWidth(0), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
			rep.OnSubmit(func() { a.ReplaceAllInSearch() })
			rep.OnKey(func(k ui.KeyEvent) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					if a.searchReplaceRunning().Peek() {
						a.CancelReplaceAll()
						return true
					}
					a.focusActiveEditor()
					return true
				}
				return false
			})
			if a.search.focusReplace {
				a.search.focusReplace = false
				rep.Focus()
				if cur := a.search.replace.Peek(); cur != "" {
					rep.SetTextSelection(0, utf8.RuneCountInString(cur))
				}
			}
			ui.Button("Replace All").Style(styleBoxButton, s.Height(26), s.NoShrink(true)).Tooltip("Replace all matches; regex mode uses RE2 syntax and expands $1/${name}").OnClick(func() { a.ReplaceAllInSearch() })
		})
		ui.Show(func() bool { return a.searchReplaceRunning().Get() }, func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("Replacing… %d files done", a.searchReplaceProgress().Get())
				}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Button("Cancel").Style(styleBoxButton, s.Height(26), s.NoShrink(true)).Tooltip("Cancel Replace All; files already replaced stay changed").OnClick(func() { a.CancelReplaceAll() })
			})
		})
		list := ui.List(a.search.rowsMemo,
			func(row searchRow) string { return row.ID },
			func(row searchRow, r ui.ListRow) {
				if row.Header {
					dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(row.Rel)))
					hasDir := dir != "." && dir != ""
					headerRow := ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Gap(6), s.Padding(0, 8), s.Align(s.Center))
					headerRow.OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind != ui.PointerPress || ev.Button != 0 {
							return
						}
						if a.search.headerSuppressRel == row.Rel && time.Since(a.search.headerSuppressAt) < 150*time.Millisecond {
							return
						}
						if ev.Clicks >= 2 {
							a.cancelPendingSearchHeaderClick()
							a.search.headerSuppressRel = row.Rel
							a.search.headerSuppressAt = time.Now()
							a.toggleSearchFileFold(row.Rel)
							return
						}
						a.search.headerPressRel = row.Rel
						a.search.headerPressAt = time.Now()
						a.search.sel.Set(row.ID)
						a.scheduleSearchHeaderJump(row.Rel)
					})
					headerRow.Children(func() {
						chev := ui.Button("").Style(s.Width(20), s.Height(20), s.Padding(0), s.Radius(radiusControl),
							s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
							s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
							ui.Animate(motionMicro)).FocusRing(false).
							Label(func() string {
								if a.search.foldVer != nil {
									_ = a.search.foldVer.Get()
								}
								if a.search.collapsed[row.Rel] {
									return "Expand " + filepath.Base(row.Rel)
								}
								return "Collapse " + filepath.Base(row.Rel)
							}).
							OnPointer(func(ev ui.PointerEvent) {
								if ev.Kind == ui.PointerPress && ev.Button == 0 {
									a.search.headerSuppressRel = row.Rel
									a.search.headerSuppressAt = time.Now()
									a.cancelPendingSearchHeaderClick()
								}
							}).
							OnClick(func() {
								a.cancelPendingSearchHeaderClick()
								a.toggleSearchFileFold(row.Rel)
							})
						chev.Children(func() {
							ui.Icon(iconChevronRight).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(colChromeMuted), ui.Animate(motionChevron),
								s.Dynamic(func() s.Attr {
									if a.search.foldVer != nil {
										_ = a.search.foldVer.Get()
									}
									if a.search.collapsed[row.Rel] {
										return s.Rotate(0)
									}
									return s.Rotate(90)
								}))
						})
						name := ui.Text(filepath.Base(row.Rel)).Style(s.FontWeight(s.Semibold), s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.MinWidth(0))
						if !hasDir {
							name.Style(s.Grow(1))
						}
						if hasDir {
							ui.Text(dir).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).Tooltip(dir)
						}
						ui.Row().Style(s.Height(18), s.Padding(0, 6), s.Radius(9), s.Background(colButtonHover),
							s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
							ui.Text(fmt.Sprint(row.Count)).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(colChromeMuted), s.SingleLine(true))
						})
						if row.Dirty {
							ui.Text("•").Style(s.FontSize(12), s.TextColor(colWarning), s.NoShrink(true)).
								Tooltip("Unsaved buffer: matches from editor memory")
						}
						a.searchFileReplaceButton(row.Rel)
					})
					return
				}
				a.armRowReclick(r.Element(), func() string { return row.Rel },
					func() bool { return a.search.sel.Peek() == row.ID },
					func() { a.activateSearchRow(row) })
				ui.Column().Style(s.Gap(2), s.Padding(2, 8, 2, 8)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(fmt.Sprint(row.Line)).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(colChromeMuted), s.Width(26), s.TextAlign(s.End), s.SingleLine(true), s.NoShrink(true))
						if pre, hit, post := splitHighlight(row.Text, row.Col, row.Len); hit != "" {
							if pre != "" {
								ui.Text(pre).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.MinWidth(0))
							}
							ui.Text(hit).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Accent), s.Background(colSelection), s.SingleLine(true), s.MinWidth(0))
							if post != "" {
								ui.Text(post).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							}
						} else {
							ui.Text(row.Text).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						}
						a.searchHitReplaceButton(row.ID)
					})
					ui.Show(func() bool {
						return a.search.preview != nil && a.search.preview.Get().active()
					}, func() {
						ui.Column().Style(styleCollapseVertMotion, s.Gap(2), s.Width(s.Fill), s.Padding(0, 0, 0, 34)).Children(func() {
							ui.Text(func() string {
								if _, ok := a.search.preview.Get().line(row.Text); !ok {
									return ""
								}
								return "− " + row.Text
							}).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(colError), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							ui.Text(func() string {
								newLine, ok := a.search.preview.Get().line(row.Text)
								if !ok {
									return ""
								}
								return "+ " + newLine
							}).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.LightDark(s.Hex("#1a7f1a"), s.Hex("#4ec94e"))), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						})
					})
				})
			})
		list.Style(s.Grow(1), s.Width(s.Fill), s.Cursor(s.CursorPointer)).
			Select(a.search.sel).
			SelectionColor(colSelection).
			EstimatedRowHeight(a.listRowHeight(22)).
			MoveAnimation(motionListMove).
			RowLabel(func(row searchRow) string { return row.Rel }).
			OnActivate(func(row searchRow) { a.activateSearchRow(row) })
		a.search.listEl = list.Element
		list.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				if a.searchReplaceRunning().Peek() {
					a.CancelReplaceAll()
					return true
				}
				a.focusSearchQuery()
				return true
			}
			return false
		})
		ui.Show(func() bool {
			return a.search.running.Get() && len(a.search.results.Get()) == 0
		}, func() { loadingPane("Searching…") })
		ui.Show(func() bool {
			if a.search.running.Get() || !a.search.ran.Get() || len(a.search.results.Get()) > 0 || a.search.query.Get() == "" {
				return false
			}
			return a.errorEntries == nil || latestSearchError(a.errorEntries.Get()) == ""
		}, func() { emptyPane("No results found") })
		ui.Show(func() bool {
			if a.search.running.Get() || !a.search.ran.Get() || len(a.search.results.Get()) > 0 || a.errorEntries == nil {
				return false
			}
			return latestSearchError(a.errorEntries.Get()) != ""
		}, func() {
			offlineBanner(latestSearchError(a.errorEntries.Peek()), nil)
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
			emptyPane("Type to search the project. Results appear as you type.")
		})
	})
}

// activateSearchRow opens one result row. File headers single-click to jump
// to their first match (expanding first when collapsed); pointer clicks defer
// briefly so a double-click folds cleanly without jumping.
func (a *App) activateSearchRow(row searchRow) {
	if row.Header {
		if a.search.headerSuppressRel == row.Rel && time.Since(a.search.headerSuppressAt) < 150*time.Millisecond {
			a.search.headerSuppressRel = ""
			return
		}
		if a.search.headerPressRel == row.Rel && time.Since(a.search.headerPressAt) < 500*time.Millisecond {
			a.search.headerPressRel = ""
			a.scheduleSearchHeaderJump(row.Rel)
			return
		}
		a.jumpToFirstSearchHit(row.Rel)
		return
	}
	a.openSearchHit(row)
}

func (a *App) cancelPendingSearchHeaderClick() {
	if a.search.headerClickTimer != nil {
		a.search.headerClickTimer.Stop()
		a.search.headerClickTimer = nil
	}
	a.search.headerClickRel = ""
}

func (a *App) scheduleSearchHeaderJump(rel string) {
	a.cancelPendingSearchHeaderClick()
	a.search.headerClickRel = rel
	a.search.headerClickTimer = bg.AfterFunc(searchHeaderDblClickDelay, func() {
		a.postRun(func() {
			if a.search.headerClickRel != rel {
				return
			}
			a.search.headerClickTimer = nil
			a.search.headerClickRel = ""
			a.jumpToFirstSearchHit(rel)
		})
	})
}

func (a *App) toggleSearchFileFold(rel string) {
	if a.search.collapsed == nil {
		a.search.collapsed = map[string]bool{}
	}
	a.search.collapsed[rel] = !a.search.collapsed[rel]
	if a.search.foldVer != nil {
		a.search.foldVer.Update(func(v int) int { return v + 1 })
	}
}

func (a *App) allSearchFilesCollapsed() bool {
	if a.search.foldVer != nil {
		_ = a.search.foldVer.Get()
	}
	hits := a.search.results.Get()
	if len(hits) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, h := range hits {
		if seen[h.Rel] {
			continue
		}
		seen[h.Rel] = true
		if !a.search.collapsed[h.Rel] {
			return false
		}
	}
	return len(seen) > 0
}

func (a *App) toggleCollapseAllSearchFiles() {
	a.cancelPendingSearchHeaderClick()
	hits := a.search.results.Peek()
	if len(hits) == 0 {
		return
	}
	expand := true
	seen := map[string]bool{}
	for _, h := range hits {
		if seen[h.Rel] {
			continue
		}
		seen[h.Rel] = true
		if !a.search.collapsed[h.Rel] {
			expand = false
			break
		}
	}
	if a.search.collapsed == nil {
		a.search.collapsed = map[string]bool{}
	}
	if expand {
		clear(a.search.collapsed)
	} else {
		for _, h := range hits {
			a.search.collapsed[h.Rel] = true
		}
	}
	if a.search.foldVer != nil {
		a.search.foldVer.Update(func(v int) int { return v + 1 })
	}
}

func (a *App) firstSearchHitForRel(rel string) (searchRow, bool) {
	for _, h := range a.search.results.Peek() {
		if h.Rel != rel {
			continue
		}
		rawCol := 0
		if h.Len > 0 {
			rawCol = h.Lead + h.Col
		}
		return searchRow{
			ID: h.ID, Rel: h.Rel, Line: h.Line, Text: h.Text,
			Col: h.Col, Len: h.Len, RawCol: rawCol, Dirty: h.Dirty,
		}, true
	}
	return searchRow{}, false
}

func (a *App) jumpToFirstSearchHit(rel string) {
	if a.search.collapsed[rel] {
		a.search.collapsed[rel] = false
		if a.search.foldVer != nil {
			a.search.foldVer.Update(func(v int) int { return v + 1 })
		}
	}
	hit, ok := a.firstSearchHitForRel(rel)
	if !ok {
		return
	}
	a.search.sel.Set(hit.ID)
	a.openSearchHit(hit)
}

// openSearchHit opens row's file at its match line/column and selects the
// matched span when its byte length is known. Remote targets preload off
// the UI thread before the preview opens.
func (a *App) openSearchHit(row searchRow) {
	pos := editor.Pos{Line: row.Line - 1, Col: row.RawCol}
	a.preloadDocThen(row.Rel, func() {
		var d *buffers.Doc
		if a.effectiveSearchOpenMode() == "float" {
			d = a.openPreviewRel(row.Rel, nil)
		} else {
			d = a.openSearchPreview(row.Rel, nil)
		}
		a.selectSearchHit(row, pos, d)
	})
}

func (a *App) selectSearchHit(row searchRow, pos editor.Pos, d *buffers.Doc) {
	if d == nil || d.Buffer == nil {
		return
	}
	if st := a.focusedEditorStateFor(d); st != nil {
		a.applyPendingGoto(st, d, pos, row.Len, true)
	}
}

// focusSearchResults moves the selection to the first (last=false) or
// last match row — headers are skipped — and gives the results list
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

// focusSearchQuery returns the keyboard to the search input.
func (a *App) focusSearchQuery() {
	if a.search.inputEl.Valid() {
		a.search.inputEl.Focus()
	}
}

// focusSearchQuerySelect focuses the already-mounted search input and selects
// its text so typing replaces the previous query; returns false if unmounted.
func (a *App) focusSearchQuerySelect() bool {
	if a.search.inputField != nil && a.search.inputField.Valid() {
		a.search.inputField.Focus()
		if cur := a.search.query.Peek(); cur != "" {
			a.search.inputField.SetTextSelection(0, utf8.RuneCountInString(cur))
		}
		return true
	}
	if a.search.inputEl.Valid() {
		a.search.inputEl.Focus()
		return true
	}
	return false
}

// focusSearchReplaceSelect focuses the already-mounted replace input and
// selects its text; returns false if unmounted.
func (a *App) focusSearchReplaceSelect() bool {
	if a.search.replaceField != nil && a.search.replaceField.Valid() {
		a.search.replaceField.Focus()
		if cur := a.search.replace.Peek(); cur != "" {
			a.search.replaceField.SetTextSelection(0, utf8.RuneCountInString(cur))
		}
		return true
	}
	return false
}

// stateHoverColor is the hover fill for a build-time-selected row
func stateHoverColor(on bool, onHover s.Color) s.Color {
	if on {
		return onHover
	}
	return colChromeHover
}

// searchToggle is one Aa/ab/.* option toggle button; active shows
func (a *App) searchToggle(label string, sig *ui.Signal[bool], tip string) ui.Element {
	hover := ui.NewSignal(false)
	el := ui.Button(label).Style(
		s.Height(22), s.Width(28), s.Padding(0), s.Radius(radiusControl-2), s.BorderWidth(0), s.FontSize(11), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if sig.Get() {
				return s.Palette.Accent
			}
			if hover.Get() {
				return colChromeHover
			}
			return s.Transparent
		}),
		s.TextColor(func() s.Color {
			if sig.Get() {
				return s.Palette.AccentText
			}
			return colChromeMuted
		}),
		s.Checked(s.Background(s.Palette.Accent)),
		ui.Animate(motionSelected),
	).Checked(func() bool { return sig.Get() }).Label(tip).Tooltip(tip)
	el.OnHover(func(in bool) { hover.Set(in) })
	el.OnClick(func() {
		sig.Set(!sig.Peek())
		a.scheduleSearch()
	})
	return el
}
