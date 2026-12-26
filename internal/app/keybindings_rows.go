package app

import (
	"encoding/json"
	"fmt"
	"slices"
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
	if len(r.ConflictTitles) >= 2 {
		return locales.KeybindingsConflictMulti(strings.Join(r.ConflictTitles, ", "))
	}
	if r.Conflict != nil {
		return kbConflictTooltip(r.Conflict)
	}
	return locales.KeybindingsConflictShare()
}

func kbUnifiedRows(appRows []kbCommandRow, edRows []editorKbRow) []kbUnifiedRow {
	rows := make([]kbUnifiedRow, 0, len(appRows)+len(edRows))
	for _, r := range appRows {
		// Drop the action closure so kbDisplayRow stays comparable for ui.List reuse.
		r.Cmd.Run = nil
		cat := r.Cmd.Category
		if cat == "" {
			cat = locales.SettingsCategoryGeneral()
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

// kbDisplayRow is one virtualized row in the shortcuts page: either a
// category/group header or a command row.
type kbDisplayRow struct {
	Key    string
	Header string
	Row    kbUnifiedRow
	ByKey  bool
}

// Equal lets MyGo's ui.List reuse unchanged rows in O(1) without reflect.DeepEqual.
func (a kbDisplayRow) Equal(b kbDisplayRow) bool {
	if a.Key != b.Key || a.Header != b.Header || a.ByKey != b.ByKey {
		return false
	}
	if a.Header != "" {
		return true
	}
	ar, br := a.Row, b.Row
	if ar.ID != br.ID || ar.Title != br.Title || ar.Category != br.Category ||
		ar.Source != br.Source || ar.ChordText != br.ChordText ||
		ar.Placeholder != br.Placeholder || ar.IsEditor != br.IsEditor ||
		len(ar.ConflictTitles) != len(br.ConflictTitles) ||
		(ar.Conflict == nil) != (br.Conflict == nil) {
		return false
	}
	if ar.Conflict != nil && (ar.Conflict.Chord != br.Conflict.Chord || ar.Conflict.Kind != br.Conflict.Kind || !slices.Equal(ar.Conflict.Parties, br.Conflict.Parties)) {
		return false
	}
	for i := range ar.ConflictTitles {
		if ar.ConflictTitles[i] != br.ConflictTitles[i] {
			return false
		}
	}
	return true
}

func buildKBDisplayRows(filtered []kbUnifiedRow, view int) []kbDisplayRow {
	out := make([]kbDisplayRow, 0, len(filtered)+8)
	if view == 1 {
		assigned, unassigned := kbByKeyRows(filtered)
		for _, r := range assigned {
			out = append(out, kbDisplayRow{Key: "r\x001\x00" + r.ID, Row: r, ByKey: true})
		}
		if len(unassigned) > 0 {
			out = append(out, kbDisplayRow{Key: "h\x001\x00unassigned", Header: locales.KeybindingsUnassigned()})
			for _, r := range unassigned {
				out = append(out, kbDisplayRow{Key: "r\x001\x00" + r.ID, Row: r, ByKey: true})
			}
		}
		return out
	}
	for _, g := range kbGroupByCategory(filtered) {
		out = append(out, kbDisplayRow{Key: "h\x000\x00" + g.Category, Header: g.Category})
		for _, r := range g.Rows {
			out = append(out, kbDisplayRow{Key: "r\x000\x00" + r.ID, Row: r})
		}
	}
	return out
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
	if !confirmAction(a, locales.KeybindingsResetAllConfirm(), locales.KeybindingsResetAllOk()) {
		return
	}
	canonicals := make([]string, 0, len(a.kbOverrideIDs()))
	for _, id := range a.kbOverrideIDs() {
		canonical, _, err := a.resolveKeybindingTarget(id)
		if err != nil {
			a.toastError(locales.ToastKeybindingsError(err.Error()))
			return
		}
		canonicals = append(canonicals, canonical)
	}
	a.enqueueKeybindingMutation(func(raws []json.RawMessage, valid map[string]bool) ([]json.RawMessage, error) {
		for _, canonical := range canonicals {
			var err error
			raws, err = filterKeybindingRawsWith(raws, canonical, valid)
			if err != nil {
				return nil, err
			}
		}
		return raws, nil
	})
}

func (a *App) kbSourcePillEl(id string, src kbRowSource) {
	pillColor := colChromeMuted
	switch src {
	case kbSrcUser:
		pillColor = s.Palette.Accent
	case kbSrcUnbound:
		pillColor = colWarning
	}
	ui.Row().Style(s.Width(kbSrcColW), s.Justify(s.End), s.Align(s.Center)).
		Label("kb-src:" + id).Children(func() {
		ui.Text(src.label()).Style(s.FontSize(11), s.TextColor(pillColor),
			s.Background(colButtonBG), s.Padding(2, 8), s.Radius(radiusControl), s.SingleLine(true), ui.Animate(motionTheme)).
			Tooltip(kbSourceTooltip(src))
	})
}

// kbCellActions holds the inline icon-button metadata rendered at the
// trailing edge of a row's Keybinding cell on hover or focus.
type kbCellActions struct {
	id           string
	title        string
	src          kbRowSource
	defaultChord string
	twoPart      bool
	handled      bool
}

var styleKbCellIconBtn = s.Of(
	s.Width(24), s.Height(24), s.Padding(0), s.NoShrink(true),
	s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent),
	s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
	s.TextColor(colChromeMuted), s.Cursor(s.CursorPointer),
	s.Justify(s.Center), s.Align(s.Center),
	ui.Animate(motionMicro),
)

func (a *App) kbCellActionsEl(act kbCellActions) {
	showReset := !act.handled && (act.src != kbSrcDefault || act.twoPart)
	removeSrc := act.src
	if act.twoPart {
		removeSrc = kbSrcUser
	}
	showRemove := !act.handled && act.src != kbSrcUnbound && (removeSrc == kbSrcUser || act.defaultChord != "")
	if !showReset && !showRemove {
		return
	}
	ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true),
		s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1))).Children(func() {
		if showReset {
			ui.Button("").Style(styleKbCellIconBtn).FocusRing(false).
				Label(act.title + " reset").
				Tooltip(locales.KeybindingsResetRowTip()).
				Children(func() {
					ui.Icon(iconKbReset).Style(s.Width(13), s.Height(13))
				}).
				OnClick(func() { a.kbResetRow(act.id) })
		}
		if showRemove {
			ui.Button("").Style(styleKbCellIconBtn).FocusRing(false).
				Label(act.title + " remove").
				Tooltip(locales.KeybindingsRemoveRowTip()).
				Children(func() {
					ui.Icon(iconKbRemove).Style(s.Width(13), s.Height(13))
				}).
				OnClick(func() { a.kbRemoveRow(act.id, removeSrc, act.defaultChord) })
		}
	})
}

var kbKeyCapNames = map[string]string{
	"enter": "Enter", "escape": "Esc", "space": "Space", "tab": "Tab",
	"backspace": "Backspace", "delete": "Delete", "insert": "Insert",
	"home": "Home", "end": "End", "pageup": "PageUp", "pagedown": "PageDown",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"minus": "-", "equal": "=", "comma": ",", "period": ".",
	"slash": "/", "backslash": "\\", "semicolon": ";", "quote": "'",
	"bracketleft": "[", "bracketright": "]", "backquote": "`",
}

func kbKeyCapName(k ui.Key) string {
	name, ok := canonicalKeyName(k)
	if !ok {
		return fmt.Sprintf("key%d", int(k))
	}
	if label, ok := kbKeyCapNames[name]; ok {
		return label
	}
	if len(name) == 1 {
		return strings.ToUpper(name)
	}
	return strings.ToUpper(name[:1]) + name[1:] // f1 -> F1, f12 -> F12
}

// kbKeyCapLabels flattens one chord part into its caps, e.g.
// Ctrl+Shift+V; kbKeyCapsEl joins parts with ",".
func kbKeyCapLabels(p chordPart) []string {
	var labels []string
	if p.Mods&ui.Ctrl != 0 {
		labels = append(labels, "Ctrl")
	}
	if p.Mods&ui.Super != 0 {
		labels = append(labels, "Cmd")
	}
	if p.Mods&ui.Alt != 0 {
		labels = append(labels, "Alt")
	}
	if p.Mods&ui.Shift != 0 {
		labels = append(labels, "Shift")
	}
	return append(labels, kbKeyCapName(p.Key))
}

func kbKeyCapsEl(parts []chordPart, muted bool) {
	ui.Row().Style(s.Gap(3), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		for i, p := range parts {
			if i > 0 {
				ui.Text(",").Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			}
			for _, label := range kbKeyCapLabels(p) {
				textColor := colChromeText
				bg := colButtonHover
				if muted {
					textColor = colChromeMuted
					bg = colChromeHover
				}
				ui.Text(label).Style(s.FontSize(11), s.TextColor(textColor),
					s.Background(bg), s.Padding(2, 6), s.Radius(4), s.SingleLine(true))
			}
		}
	})
}

func (a *App) kbWrapValidate(fn func(ui.KeyShortcut) error) func(ui.KeyShortcut) error {
	return func(ks ui.KeyShortcut) error {
		err := fn(ks)
		if err != nil {
			a.kbRecErrSig().Set(err.Error())
		} else {
			a.kbRecErrSig().Set("")
		}
		return err
	}
}

// kbRecorderWrapEl overlays the keycaps (or the recording hint) and
// inline hover Reset/Remove icon buttons on the native recorder.
func (a *App) kbRecorderWrapEl(rec *ui.ShortcutRecorderElement, id, label string, display []chordPart, placeholder string, src kbRowSource, disabled bool, tooltip string, act kbCellActions) {
	if a.kbRecEls == nil {
		a.kbRecEls = map[string]*ui.ShortcutRecorderElement{}
	}
	a.kbRecEls[id] = rec
	ui.Row().Style(s.Width(func() float32 { return a.kbKeyColWidth() }), s.Height(28),
		s.Padding(0, 4, 0, 8), s.Gap(4), s.Align(s.Center),
		s.Radius(radiusControl), s.Background(colInputBG), ui.Animate(motionTheme)).Children(func() {
		// The native recorder stays mounted at width 0: it keeps global
		// key capture and Esc handling, while the keycaps (or the
		// recording hint) show in its place.
		rec.Style(s.Width(0), s.MinWidth(0), s.Height(28), s.Opacity(0), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
		ui.Show(func() bool { return a.kbRecordingID.Get() != id }, func() {
			caps := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
				s.Gap(3), s.Align(s.Center), s.Justify(s.Start))
			caps.Label(label).Role(ui.RoleButton)
			if tooltip != "" {
				caps.Tooltip(tooltip)
			}
			if !disabled {
				caps.Style(s.Cursor(s.CursorPointer))
				caps.OnClick(func() { a.kbStartRecording(id) })
			}
			caps.Children(func() {
				if len(display) > 0 {
					kbKeyCapsEl(display, src == kbSrcUnbound)
					return
				}
				if src == kbSrcUnbound {
					ui.Text(locales.KeybindingsUnbound()).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
					return
				}
				// Unbound-by-default rows stay visually empty; the hint
				// appears only while the row is hovered or focused, so a
				// long list is not a wall of "Record shortcut" chips.
				ui.Text(placeholder).Style(s.FontSize(11), s.TextColor(colChromeMuted),
					s.SingleLine(true), s.Opacity(0),
					s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)))
			})
			a.kbCellActionsEl(act)
		})
		ui.Show(func() bool { return a.kbRecordingID.Get() == id }, func() {
			ui.Text(func() string {
				if err := a.kbRecErrSig().Get(); err != "" {
					return err
				}
				return locales.KeybindingsPressKeys()
			}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.SingleLine(true),
				s.TextColor(func() s.Color {
					if a.kbRecErrSig().Get() != "" {
						return colWarning
					}
					return s.Palette.Accent
				}))
		})
	})
}

func (a *App) kbByKeyRowEl(row kbUnifiedRow) {
	defaultChord := ""
	if !row.IsEditor && row.App.Cmd.DefaultKey != 0 {
		defaultChord = renderChord([]chordPart{{Mods: row.App.Cmd.DefaultMods, Key: row.App.Cmd.DefaultKey}})
	}
	a.kbRowShell(row.ID, func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(row.Category).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
				a.kbConflictBadgeEl(row)
			})
			ui.Text(row.ID).Style(s.FontSize(12), s.TextColor(colChromeMuted),
				s.Font("monospace"), s.SingleLine(true))
		})
		// Shortcut chip: the recorder itself (same signal as By Command),
		// so recording works directly from this view.
		if row.IsEditor {
			a.kbEditorRecorderEl(row.Ed, row)
		} else {
			a.kbAppRecorderEl(row.App, row, defaultChord)
		}
		a.kbSourcePillEl(row.ID, row.Source)
	})
}

func (a *App) kbConflictBadgeEl(row kbUnifiedRow) {
	if !row.conflicted() {
		return
	}
	ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Icon(iconWarning).Style(s.Width(13), s.Height(13), s.TextColor(colWarning)).
			Tooltip(row.conflictTooltip()).Label("Shortcut conflict")
		ui.Text(locales.KeybindingsConflict()).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(colWarning),
			s.SingleLine(true)).
			Tooltip(row.conflictTooltip()).Label(row.Title + " conflict")
	})
}

func (a *App) kbAppRecorderEl(row kbCommandRow, uni kbUnifiedRow, defaultChord string) {
	cmd, sig := row.Cmd, a.kbRecSig(row.Cmd.ID)
	rec := ui.ShortcutRecorder(sig)
	rec.Label(cmd.Title + " shortcut").
		Placeholder("").
		Validate(a.kbWrapValidate(a.kbValidateRecorder(cmd.ID, row.Parts))).
		OnRecording(func(on bool) {
			if on {
				a.kbRecErrSig().Set("")
				a.kbRecordingID.Set(cmd.ID)
				return
			}
			a.kbCommitRecording(cmd.ID, sig)
		})
	tooltip := ""
	if uni.conflicted() {
		tooltip = uni.conflictTooltip()
	}
	act := kbCellActions{
		id: cmd.ID, title: cmd.Title, src: row.Source,
		defaultChord: defaultChord, twoPart: row.TwoPart, handled: cmd.EditorHandled,
	}
	a.kbRecorderWrapEl(rec, cmd.ID, cmd.Title+" shortcut", row.DisplayParts, row.Placeholder, row.Source, cmd.EditorHandled, tooltip, act)
	if cmd.EditorHandled {
		rec.Disabled(true).Tooltip(locales.KeybindingsBuiltinNote())
	}
}

func (a *App) kbEditorRecorderEl(row editorKbRow, uni kbUnifiedRow) {
	sig := a.kbRecSig(row.ID)
	rec := ui.ShortcutRecorder(sig)
	rec.Label(row.Title + " shortcut").
		Placeholder("").
		Validate(a.kbWrapValidate(a.kbValidateEditorRecorder(row))).
		OnRecording(func(on bool) {
			if on {
				a.kbRecErrSig().Set("")
				a.kbRecordingID.Set(row.ID)
				return
			}
			a.kbCommitEditorRecording(row, sig)
		})
	tooltip := ""
	if uni.conflicted() {
		tooltip = uni.conflictTooltip()
	}
	act := kbCellActions{
		id: row.ID, title: row.Title, src: row.Source,
		defaultChord: renderChord(row.DefaultParts),
	}
	a.kbRecorderWrapEl(rec, row.ID, row.Title+" shortcut", row.DisplayParts, row.Placeholder, row.Source, false, tooltip, act)
}
