package app

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

// kbUnifiedRow normalizes app and editor rows for grouping, by-key
// sorting, conflict display, and counts.
type kbUnifiedRow struct {
	ID             string
	Title          string
	Category       string
	Source         kbRowSource
	Parts          []chordPart
	ChordText      string
	Placeholder    string
	Conflict       *keybindingConflict
	ConflictTitles []string
	IsEditor       bool
	App            kbCommandRow
	Ed             editorKbRow
}

func (r kbUnifiedRow) conflicted() bool {
	return r.Conflict != nil || len(r.ConflictTitles) >= 2
}

func (r kbUnifiedRow) conflictTooltip() string {
	if r.Conflict != nil {
		return kbConflictTooltip(r.Conflict)
	}
	return "Conflict: multiple commands share this chord: " + strings.Join(r.ConflictTitles, ", ")
}

func kbUnifiedRows(appRows []kbCommandRow, edRows []editorKbRow) []kbUnifiedRow {
	rows := make([]kbUnifiedRow, 0, len(appRows)+len(edRows))
	for _, r := range appRows {
		cat := r.Cmd.Category
		if cat == "" {
			cat = "General"
		}
		rows = append(rows, kbUnifiedRow{
			ID: r.Cmd.ID, Title: r.Cmd.Title, Category: cat, Source: r.Source,
			Parts: r.Parts, ChordText: r.ChordText, Placeholder: r.Placeholder,
			Conflict: r.Conflict, App: r,
		})
	}
	for _, r := range edRows {
		rows = append(rows, kbUnifiedRow{
			ID: r.ID, Title: r.Title, Category: "Editor", Source: r.Source,
			Parts: r.Parts, ChordText: r.ChordText, Placeholder: r.Placeholder,
			Conflict: r.Conflict, IsEditor: true, Ed: r,
		})
	}
	byChord := map[string][]int{}
	for i, r := range rows {
		if r.Parts == nil {
			continue
		}
		k := chordMapKey(r.Parts)
		byChord[k] = append(byChord[k], i)
	}
	for _, idxs := range byChord {
		if len(idxs) < 2 {
			continue
		}
		titles := make([]string, 0, len(idxs))
		for _, i := range idxs {
			titles = append(titles, rows[i].Title)
		}
		for _, i := range idxs {
			rows[i].ConflictTitles = titles
		}
	}
	return rows
}

type kbCategoryGroup struct {
	Category string
	Rows     []kbUnifiedRow
}

func kbGroupByCategory(rows []kbUnifiedRow) []kbCategoryGroup {
	var groups []kbCategoryGroup
	index := map[string]int{}
	for _, r := range rows {
		i, ok := index[r.Category]
		if !ok {
			i = len(groups)
			index[r.Category] = i
			groups = append(groups, kbCategoryGroup{Category: r.Category})
		}
		groups[i].Rows = append(groups[i].Rows, r)
	}
	return groups
}

func kbModTuple(m ui.Modifiers) [4]int {
	bit := func(on bool) int {
		if on {
			return 0
		}
		return 1
	}
	return [4]int{bit(m&ui.Ctrl != 0), bit(m&ui.Super != 0), bit(m&ui.Alt != 0), bit(m&ui.Shift != 0)}
}

func kbKeyName(k ui.Key) string {
	if name, ok := canonicalKeyName(k); ok {
		return name
	}
	return fmt.Sprintf("key%d", int(k))
}

func kbChordLess(a, b []chordPart) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		ta, tb := kbModTuple(a[i].Mods), kbModTuple(b[i].Mods)
		if ta != tb {
			for j := range ta {
				if ta[j] != tb[j] {
					return ta[j] < tb[j]
				}
			}
		}
		na, nb := kbKeyName(a[i].Key), kbKeyName(b[i].Key)
		if na != nb {
			return na < nb
		}
	}
	return len(a) < len(b)
}

// kbByKeyRows splits rows into assigned (sorted by key then title)
// and unassigned (sorted by title, listed last by the caller).
func kbByKeyRows(rows []kbUnifiedRow) (assigned, unassigned []kbUnifiedRow) {
	for _, r := range rows {
		if r.Parts == nil {
			unassigned = append(unassigned, r)
		} else {
			assigned = append(assigned, r)
		}
	}
	sort.SliceStable(assigned, func(i, j int) bool {
		a, b := assigned[i], assigned[j]
		if !partsEqual(a.Parts, b.Parts) {
			return kbChordLess(a.Parts, b.Parts)
		}
		ta, tb := strings.ToLower(a.Title), strings.ToLower(b.Title)
		if ta != tb {
			return ta < tb
		}
		return a.ID < b.ID
	})
	sort.SliceStable(unassigned, func(i, j int) bool {
		ta, tb := strings.ToLower(unassigned[i].Title), strings.ToLower(unassigned[j].Title)
		if ta != tb {
			return ta < tb
		}
		return unassigned[i].ID < unassigned[j].ID
	})
	return assigned, unassigned
}

func kbMatchesUnified(row kbUnifiedRow, words []string) bool {
	if len(words) == 0 {
		return true
	}
	src := row.Source.label()
	hay := strings.ToLower(row.Title + " " + row.ID + " " + row.Category + " " +
		row.ChordText + " " + row.Placeholder + " " + src)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func kbFilterUnified(rows []kbUnifiedRow, words []string) []kbUnifiedRow {
	var out []kbUnifiedRow
	for _, r := range rows {
		if kbMatchesUnified(r, words) {
			out = append(out, r)
		}
	}
	return out
}

type kbPageCounts struct {
	Total     int
	Custom    int
	Conflicts int
}

func kbCounts(rows []kbUnifiedRow) kbPageCounts {
	c := kbPageCounts{Total: len(rows)}
	conflictChords := map[string]bool{}
	for _, r := range rows {
		custom := r.Source != kbSrcDefault
		if !r.IsEditor && r.App.TwoPart {
			custom = true
		}
		if custom {
			c.Custom++
		}
		if r.conflicted() {
			k := ""
			if r.Parts != nil {
				k = chordMapKey(r.Parts)
			} else {
				k = r.ChordText
			}
			if k != "" {
				conflictChords[k] = true
			} else if r.Conflict != nil {
				conflictChords[r.Conflict.Chord] = true
			}
		}
	}
	c.Conflicts = len(conflictChords)
	return c
}

// kbOverrideIDs is the distinct canonical IDs with a recognized
// user row in the model (custom chord, two-part, or "-cmd" unbind).
func (a *App) kbOverrideIDs() []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, r := range a.kbModel.Rows {
		switch r.Class {
		case kbClassAppSingle, kbClassAppTwo:
			add(r.CommandID)
		case kbClassEditor:
			add(canonicalEditorID(r.EditorName))
		}
	}
	return ids
}

func (a *App) kbHasOverrides() bool { return len(a.kbOverrideIDs()) > 0 }

func (a *App) kbResetAll() {
	if !confirmAction(a, "Remove every custom keyboard shortcut from keybindings.json? Commands return to their default shortcuts.", "Reset All") {
		return
	}
	for _, id := range a.kbOverrideIDs() {
		if err := a.resetUserKeybinding(id); err != nil {
			a.toastError(locales.ToastKeybindingsError(err.Error()))
			return
		}
	}
	a.requestKeybindingsReload()
}

func (a *App) kbByKeyRowEl(row kbUnifiedRow) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover))).Children(func() {
		// Shortcut chip: the recorder itself (same signal as By Command),
		// so recording works directly from this view.
		if row.IsEditor {
			a.kbEditorRecorderEl(row.Ed, row)
		} else {
			a.kbAppRecorderEl(row.App, row)
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(row.Category).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			})
			ui.Text(row.ID).Style(s.FontSize(11), s.TextColor(colChromeMuted),
				s.Font("monospace"), s.SingleLine(true))
		})
		pillColor := colChromeMuted
		switch row.Source {
		case kbSrcUser:
			pillColor = s.Palette.Accent
		case kbSrcUnbound:
			pillColor = colWarning
		}
		ui.Text(row.Source.label()).Style(s.FontSize(11), s.TextColor(pillColor),
			s.Background(colButtonBG), s.Padding(2, 8), s.Radius(radiusControl)).
			Tooltip(kbSourceTooltip(row.Source))
		a.kbConflictEl(row)
		if row.Source != kbSrcDefault && (row.IsEditor || !row.App.Cmd.EditorHandled) {
			ui.Button("Reset").Style(styleBoxButton).
				Label(row.Title + " reset").
				Tooltip("Remove this command's rows from keybindings.json").
				OnClick(func() { a.kbResetRow(row.ID) })
		}
	})
}

func (a *App) kbConflictEl(row kbUnifiedRow) {
	if !row.conflicted() {
		return
	}
	ui.Text("Conflict").Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(colWarning),
		s.Background(colButtonBG), s.Padding(2, 8), s.Radius(radiusControl)).
		Tooltip(row.conflictTooltip()).Label(row.Title + " conflict")
	ui.Icon(iconWarning).Style(s.Width(16), s.Height(16), s.TextColor(colWarning)).
		Tooltip(row.conflictTooltip()).Label("Shortcut conflict")
}

func (a *App) kbAppRecorderEl(row kbCommandRow, uni kbUnifiedRow) {
	cmd, sig := row.Cmd, a.kbRecSig(row.Cmd.ID)
	rec := ui.ShortcutRecorder(sig)
	rec.Label(cmd.Title + " shortcut").
		Placeholder(row.Placeholder).
		Validate(a.kbValidateRecorder(cmd.ID, row.Parts)).
		OnRecording(func(on bool) {
			if on {
				a.kbRecordingID.Set(cmd.ID)
				return
			}
			a.kbCommitRecording(cmd.ID, sig)
		})
	el := rec.Style(s.Width(168), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	if cmd.EditorHandled {
		el.Disabled(true).Tooltip("Handled natively by the editor")
	} else if uni.conflicted() {
		el.Tooltip(uni.conflictTooltip())
	}
}

func (a *App) kbEditorRecorderEl(row editorKbRow, uni kbUnifiedRow) {
	sig := a.kbRecSig(row.ID)
	rec := ui.ShortcutRecorder(sig)
	rec.Label(row.Title + " shortcut").
		Placeholder(row.Placeholder).
		Validate(a.kbValidateEditorRecorder(row)).
		OnRecording(func(on bool) {
			if on {
				a.kbRecordingID.Set(row.ID)
				return
			}
			a.kbCommitEditorRecording(row, sig)
		})
	el := rec.Style(s.Width(168), s.Height(28), s.Radius(radiusControl),
		s.BorderWidth(0), s.Background(colInputBG))
	if uni.conflicted() {
		el.Tooltip(uni.conflictTooltip())
	}
}
