package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Keyboard Shortcuts page (B3): a centered overlay card in the
// settings panel's chrome (scrim click-outside closes, global Esc
// via escShortcutOccupancy, focus returns to the editor on close).
// It lists the application command group — every registry command —
// with its effective chord derived from the B2 model (kbModel):
// a user AppSingle/Editor row wins, else a "-cmd" remove row means
// unbound, else the registry default. Below it, the Editor group
// (B4) lists every framework editor command the same way (user
// editor row, else "-editor.<name>" unbound, else the first
// DefaultBindings() default; editor-row titles from
// editor_cmds_table.go). Unrecognized rows are never edited here;
// the footer counts them. Recording goes through
// ui.ShortcutRecorder (single chord only): for editor commands the
// recorder captures the FIRST key and a two-part command keeps its
// second key (existing user row's second key first, else the
// default's). A captured chord is written back with
// setUserKeybinding and re-applied with requestKeybindingsReload.
// Two-part app chords stay unregistered (framework limitation,
// B2 spike §1) and are only noted on their row.

// iconWarning is the conflict marker: a triangle with "!" in the
// same 1.8-stroke line set as icons.go.
var iconWarning = iconSVG(
	`<path d="M12 3.5 21.5 20h-19Z" fill="none" ` + inkRound + `/>` +
		`<path d="M12 10v4" fill="none" ` + inkRound + `/>` +
		`<circle cx="12" cy="17" r="0.6" fill="#000"/>`)

// formatChordForFile renders one recorded chord as a VS Code
// keybindings.json key string. It delegates to renderChord so the
// mapping is exactly B2's inverse of parseKeybindingKey:
// ui.Ctrl -> "ctrl", ui.Super (Cmd on macOS) -> "cmd", ui.Alt ->
// "alt", ui.Shift -> "shift", in ctrl/cmd/alt/shift order, the key
// named via canonicalKeyName ("escape", "f12", "comma", letters…).
// "" when the key has no file name.
func formatChordForFile(mods ui.Modifiers, key ui.Key) string {
	return renderChord([]chordPart{{Mods: mods, Key: key}})
}

// kbRowSource is where a command's effective chord comes from.
type kbRowSource int

const (
	kbSrcDefault kbRowSource = iota // registry default (or no chord at all)
	kbSrcUser                       // a user row in keybindings.json
	kbSrcUnbound                    // only a "-cmd" remove row: default is off
)

func (src kbRowSource) label() string {
	switch src {
	case kbSrcUser:
		return "User"
	case kbSrcUnbound:
		return "Unbound"
	default:
		return "Default"
	}
}

// kbCommandRow is one page line derived from the registry + model.
type kbCommandRow struct {
	Cmd         Command
	Source      kbRowSource
	Parts       []chordPart // effective single/two-part chord; nil = none/unbound
	ChordText   string      // chordDisplay(Parts), "" when Parts nil
	Placeholder string      // recorder placeholder: effective or default-off chord
	TwoPart     bool        // has an app two-part row (unregistered)
	Conflict    *keybindingConflict
}

// kbRecSig returns the recorder signal for cmdID, creating it idle
// (zero) on first use. Signals stay zero outside a capture (see
// App.kbRecSigs); the prior value is never seeded in.
func (a *App) kbRecSig(cmdID string) *ui.Signal[ui.KeyShortcut] {
	if a.kbRecSigs == nil {
		a.kbRecSigs = map[string]*ui.Signal[ui.KeyShortcut]{}
	}
	sig, ok := a.kbRecSigs[cmdID]
	if !ok {
		sig = ui.NewSignal(ui.KeyShortcut{})
		a.kbRecSigs[cmdID] = sig
	}
	return sig
}

// buildKbRows derives every registry command's page row from the
// current model snapshot, in registry order. Conflict lookup is by
// chord display text (keybindingConflicts reports chords in that
// form).
func (a *App) buildKbRows() []kbCommandRow {
	conflicts := map[string]*keybindingConflict{}
	for _, c := range a.keybindingConflicts() {
		c := c
		conflicts[c.Chord] = &c
	}
	rows := make([]kbCommandRow, 0)
	for _, cmd := range a.commandList() {
		canonical, _, err := a.resolveKeybindingTarget(cmd.ID)
		if err != nil {
			canonical = cmd.ID
		}
		var userParts []chordPart
		removeSeen, twoPart := false, false
		for _, r := range a.kbModel.Rows {
			if !rowBelongsTo(r, canonical) {
				continue
			}
			if r.Class == kbClassAppTwo {
				twoPart = true
				continue
			}
			if r.Remove {
				removeSeen = true
				continue
			}
			userParts = r.Parts // last user row wins
		}
		row := kbCommandRow{Cmd: cmd, TwoPart: twoPart}
		switch {
		case userParts != nil:
			row.Source = kbSrcUser
			row.Parts = userParts
		case removeSeen:
			row.Source = kbSrcUnbound
		case cmd.DefaultKey != 0:
			row.Parts = []chordPart{{Mods: cmd.DefaultMods, Key: cmd.DefaultKey}}
		}
		if row.Parts != nil {
			row.ChordText = chordDisplay(row.Parts)
			row.Placeholder = row.ChordText
			if c, ok := conflicts[row.ChordText]; ok {
				row.Conflict = c
			}
		} else if row.Source == kbSrcUnbound && cmd.DefaultKey != 0 {
			row.Placeholder = cmd.KeybindingText() // default chord, greyed by the pill
		}
		if row.Placeholder == "" {
			row.Placeholder = "Record shortcut"
		}
		rows = append(rows, row)
	}
	return rows
}

// editorKbRow is one Editor-group page line (B4): a framework editor
// command with its effective chord derived from the B2 model the
// same way kbCommandRow derives an app row's. DefaultParts is the
// FIRST DefaultBindings() entry for the command (commands with
// several defaults show the first; a user rebind unbinds every
// default chord in translateEditorModel — B2 semantics, locked by
// TestTranslateEditorModel), nil when the command has no default on
// this platform.
type editorKbRow struct {
	Cmd          editor.Command
	Name         string // framework name, e.g. "toggleSoftWrap"
	ID           string // canonical keybindings.json ID, "editor.toggleSoftWrap"
	Title        string
	Source       kbRowSource
	Parts        []chordPart // effective chord; nil = none/unbound
	ChordText    string
	Placeholder  string
	DefaultParts []chordPart
	Conflict     *keybindingConflict
}

// buildEditorKbRows derives every framework editor command's page
// row, in framework command order.
func (a *App) buildEditorKbRows() []editorKbRow {
	conflicts := map[string]*keybindingConflict{}
	for _, c := range a.keybindingConflicts() {
		c := c
		conflicts[c.Chord] = &c
	}
	firstDefault := map[editor.Command][]chordPart{}
	for _, b := range editor.DefaultBindings() {
		if _, seen := firstDefault[b.Command]; !seen {
			firstDefault[b.Command] = partsOfBinding(b)
		}
	}
	rows := make([]editorKbRow, 0)
	for _, ecmd := range allEditorFrameworkCommands() {
		name := ecmd.String()
		id := canonicalEditorID(name)
		var userParts []chordPart
		removeSeen := false
		for _, r := range a.kbModel.Rows {
			if r.Class != kbClassEditor || canonicalEditorID(r.EditorName) != id {
				continue
			}
			if r.Remove {
				removeSeen = true
				continue
			}
			userParts = r.Parts // last user row wins, as in buildKbRows
		}
		row := editorKbRow{Cmd: ecmd, Name: name, ID: id,
			Title: editorCommandTitle(name), DefaultParts: firstDefault[ecmd]}
		switch {
		case userParts != nil:
			row.Source = kbSrcUser
			row.Parts = userParts
		case removeSeen:
			row.Source = kbSrcUnbound
		case row.DefaultParts != nil:
			row.Parts = row.DefaultParts
		}
		if row.Parts != nil {
			row.ChordText = chordDisplay(row.Parts)
			row.Placeholder = row.ChordText
			if c, ok := conflicts[row.ChordText]; ok {
				row.Conflict = c
			}
		} else if row.Source == kbSrcUnbound && row.DefaultParts != nil {
			row.Placeholder = chordDisplay(row.DefaultParts)
		}
		if row.Placeholder == "" {
			row.Placeholder = "Record shortcut"
		}
		rows = append(rows, row)
	}
	return rows
}

// editorKbRowMatches is kbRowMatches for an Editor-group row:
// title/ID/group/chord haystack, every query word must appear.
func editorKbRowMatches(row editorKbRow, words []string) bool {
	if len(words) == 0 {
		return true
	}
	hay := strings.ToLower(row.Title + " " + row.ID + " editor " +
		row.ChordText + " " + row.Placeholder)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// editorDefaultSecondPart returns the second part of the command's
// first two-part default binding, if any.
func editorDefaultSecondPart(cmd editor.Command) (chordPart, bool) {
	for _, b := range editor.DefaultBindings() {
		if b.Command == cmd && b.ThenKey != 0 {
			return partsOfBinding(b)[1], true
		}
	}
	return chordPart{}, false
}

// editorRecordingParts is the full chord a first-key recording on
// row writes back: the recorded first key plus, for a two-part
// command, the kept second key — the existing user row's second
// key when the effective chord is already two-part, else the
// default's second key (e.g. recording Ctrl+Alt+J on toggleFold
// writes "ctrl+alt+j ctrl+l" on Windows).
func editorRecordingParts(row editorKbRow, first chordPart) []chordPart {
	parts := []chordPart{first}
	if len(row.Parts) == 2 {
		return append(parts, row.Parts[1])
	}
	if second, ok := editorDefaultSecondPart(row.Cmd); ok {
		return append(parts, second)
	}
	return parts
}

// kbValidateEditorRecorder mirrors kbValidateRecorder for the
// Editor group, with two differences from the app side:
//   - a chord another editor USER row already owns (identical full
//     chord, or — for a two-part candidate — the same first key,
//     which the framework keymap would shadow) is refused, since
//     the appended user row would silently lose the first match;
//   - app-owned and editor-default collisions PASS and surface as
//     the EditorPriority warning on the row (the same two-tier
//     outcome the app side gets for editor collisions).
//
// Editor-internal default-vs-user duplicates are not conflicts
// under keybindingConflicts rule 3 and are not flagged.
func (a *App) kbValidateEditorRecorder(row editorKbRow) func(ui.KeyShortcut) error {
	return func(ks ui.KeyShortcut) error {
		if ks.Key == ui.KeyEscape && ks.Mods == 0 {
			return fmt.Errorf("escape closes panels and cannot be a shortcut")
		}
		if formatChordForFile(ks.Mods, ks.Key) == "" {
			return fmt.Errorf("this key cannot be recorded as a shortcut")
		}
		candidate := editorRecordingParts(row, chordPart{Mods: ks.Mods, Key: ks.Key})
		if renderChord(candidate) == "" {
			return fmt.Errorf("this key cannot be recorded as a shortcut")
		}
		if partsEqual(candidate, row.Parts) {
			return nil
		}
		for _, other := range a.buildEditorKbRows() {
			if other.ID == row.ID || other.Source != kbSrcUser || other.Parts == nil {
				continue
			}
			if partsEqual(candidate, other.Parts) {
				return fmt.Errorf("used by %s", other.Title)
			}
			if len(candidate) == 2 && partsEqual(candidate[:1], other.Parts[:1]) {
				return fmt.Errorf("used by %s", other.Title)
			}
		}
		return nil
	}
}

// kbCommitEditorRecording is kbCommitRecording for the Editor
// group: the recorded first key is completed with the kept second
// key (editorRecordingParts on a fresh row, so a model reload
// during recording cannot stale the second key) and written back
// as one editor user row. setUserKeybinding replaces the command's
// earlier user rows; translateEditorModel then unbinds every
// default chord of the command (except an identical one).
func (a *App) kbCommitEditorRecording(row editorKbRow, sig *ui.Signal[ui.KeyShortcut]) {
	a.kbRecordingID.Set("")
	v := sig.Peek()
	if v.IsZero() {
		return
	}
	sig.Set(ui.KeyShortcut{})
	fresh := row
	for _, r := range a.buildEditorKbRows() {
		if r.ID == row.ID {
			fresh = r
			break
		}
	}
	parts := editorRecordingParts(fresh, chordPart{Mods: v.Mods, Key: v.Key})
	chord := renderChord(parts)
	if chord == "" {
		a.toastError("This key cannot be saved as a shortcut.")
		return
	}
	if err := a.setUserKeybinding(row.ID, chord); err != nil {
		a.toastError("keybindings.json: " + err.Error())
		return
	}
	a.requestKeybindingsReload()
}

// kbRowMatches reports whether row survives the search query:
// every query word must appear (case-folded substring) in the
// title/ID/category/chord haystack — the settings panel's口径.
func kbRowMatches(row kbCommandRow, words []string) bool {
	if len(words) == 0 {
		return true
	}
	hay := strings.ToLower(row.Cmd.Title + " " + row.Cmd.ID + " " + row.Cmd.Category +
		" " + row.ChordText + " " + row.Placeholder)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func (a *App) openKeybindingsPage() {
	// Mutually exclusive with the settings panel: opening the page
	// from the panel's Window row swaps overlays instead of
	// stacking two scrims.
	if a.settingsOpen != nil && a.settingsOpen.Peek() {
		a.settingsOpen.Set(false)
	}
	a.kbPageQuery.Set("")
	a.kbRecordingID.Set("")
	a.kbPageOpen.Set(true)
}

func (a *App) closeKeybindingsPage() {
	a.kbPageOpen.Set(false)
	a.kbRecordingID.Set("")
	a.focusActiveEditor()
}

// kbConflictTooltip expands a conflict: the tier semantics plus
// every party (ID and source).
func kbConflictTooltip(c *keybindingConflict) string {
	var sb strings.Builder
	if c.Kind == conflictTrue {
		sb.WriteString("Conflict: multiple commands share this chord; whichever registered last wins.")
	} else {
		sb.WriteString("Conflict: while the editor is focused the editor binding wins; elsewhere this command does.")
	}
	for _, p := range c.Parties {
		name := p.ID
		if p.Remove {
			name += " (unbind)"
		}
		fmt.Fprintf(&sb, "\n%s · %s", name, p.Source)
	}
	return sb.String()
}

// kbValidateRecorder refuses a captured chord that another app
// command already effectively owns (the last registration would
// silently win), that is plain Escape (panel-close semantics; the
// recorder itself also treats plain Escape as cancel, so this is
// belt-and-braces), or that has no file name. The chord's own
// current chord and editor-default collisions pass — the latter
// are marked on the row as EditorPriority instead of refused.
func (a *App) kbValidateRecorder(ownID string, ownParts []chordPart) func(ui.KeyShortcut) error {
	return func(ks ui.KeyShortcut) error {
		if ks.Key == ui.KeyEscape && ks.Mods == 0 {
			return fmt.Errorf("escape closes panels and cannot be a shortcut")
		}
		if formatChordForFile(ks.Mods, ks.Key) == "" {
			return fmt.Errorf("this key cannot be recorded as a shortcut")
		}
		target := []chordPart{{Mods: ks.Mods, Key: ks.Key}}
		if partsEqual(target, ownParts) {
			return nil
		}
		for _, row := range a.buildKbRows() {
			if row.Cmd.ID == ownID || row.Cmd.EditorHandled || row.Parts == nil {
				continue
			}
			if partsEqual(target, row.Parts) {
				return fmt.Errorf("used by %s", row.Cmd.Title)
			}
		}
		return nil
	}
}

// kbCommitRecording runs when a recorder stops: a non-zero signal
// is exactly a captured chord (signals are zero between captures;
// Backspace/Delete clear and Escape cancel both leave zero), so
// it is written back and re-applied. The signal returns to zero
// either way, restoring the placeholder display.
func (a *App) kbCommitRecording(cmdID string, sig *ui.Signal[ui.KeyShortcut]) {
	a.kbRecordingID.Set("")
	v := sig.Peek()
	if v.IsZero() {
		return
	}
	sig.Set(ui.KeyShortcut{})
	chord := formatChordForFile(v.Mods, v.Key)
	if chord == "" {
		a.toastError("This key cannot be saved as a shortcut.")
		return
	}
	if err := a.setUserKeybinding(cmdID, chord); err != nil {
		a.toastError("keybindings.json: " + err.Error())
		return
	}
	a.requestKeybindingsReload()
}

func (a *App) kbResetRow(cmdID string) {
	if err := a.resetUserKeybinding(cmdID); err != nil {
		a.toastError("keybindings.json: " + err.Error())
		return
	}
	a.requestKeybindingsReload()
}

// --- page rendering ---

func (a *App) keybindingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(60),
		s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.RGBA(0, 0, 0, 0.22))).OnClick(func() { a.closeKeybindingsPage() })
		a.keybindingsCard()
	})
}

// kbFilteredRows computes the visible app/editor rows for the
// current search query (tracked read of kbPageQuery).
func (a *App) kbFilteredRows() ([]kbCommandRow, []editorKbRow) {
	words := matchWords(strings.TrimSpace(a.kbPageQuery.Get()))
	var filtered []kbCommandRow
	for _, r := range a.buildKbRows() {
		if kbRowMatches(r, words) {
			filtered = append(filtered, r)
		}
	}
	var filteredEditor []editorKbRow
	for _, r := range a.buildEditorKbRows() {
		if editorKbRowMatches(r, words) {
			filteredEditor = append(filteredEditor, r)
		}
	}
	return filtered, filteredEditor
}

func (a *App) keybindingsCard() {
	// The card chrome (header, search field, footer) is built
	// ONCE; only the scrolling rows body lives in ui.Dynamic, so
	// typing in the search field never remounts the SearchField
	// itself (batch34 W1, T-0084A fix 3). kbRecordingID is
	// deliberately NOT read here: rebuilding the rows on record
	// start would unmount the live recorder.
	//
	// 760x560: narrower/shorter than the settings card (880x600) —
	// the content is one scrolling list column, so the width only
	// needs title+ID, the 168px recorder, pill, warning and Reset.
	// Both dimensions clamp to the window (fix 4).
	card := ui.Column().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(a.cardWidth(760, 32, 360)), s.Height(a.cardHeight(560, 32, 280)))
		}), s.Padding(12), s.Gap(8),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
	card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeKeybindingsPage() })
	// Ancestor-chain Esc: a focused button inside the card takes
	// Escape through this before the overlay/global registrations
	// (the settings panel's global entry alone is shadowed by the
	// later markdown-preview registration). Innermost handlers
	// still win: the search field's and a recording recorder's
	// Escape are handled below this level first.
	card.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			a.closeKeybindingsPage()
			return true
		}
		return false
	})
	card.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text("Keyboard Shortcuts").Style(s.FontSize(16), s.FontWeight(s.Bold),
				s.TextColor(colChromeText), s.Grow(1))
			field := ui.SearchField(a.kbPageQuery)
			field.Placeholder("Search commands")
			field.Ref(&a.kbPageInputEl)
			search := field.Style(s.Width(240), s.Height(28), s.Radius(radiusControl),
				s.BorderWidth(0), s.Background(colInputBG))
			// Focused once at mount; the field stays mounted while
			// typing (only the rows body below rebuilds).
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape {
					a.closeKeybindingsPage()
					return true
				}
				return false
			})
			ui.Text(func() string {
				_ = a.kbReloadVer.Get()
				filtered, filteredEditor := a.kbFilteredRows()
				return fmt.Sprintf("%d commands", len(filtered)+len(filteredEditor))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
			ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
				FocusRing(false).OnClick(func() { a.closeKeybindingsPage() })
		})
		// Rows body: the ONLY region rebuilt on query/model
		// changes — header, search field and footer stay mounted.
		ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					_ = a.kbReloadVer.Get() // rebuild when the model reload lands
					filtered, filteredEditor := a.kbFilteredRows()
					if len(filtered) > 0 {
						ui.Text("Application").Style(s.FontSize(12), s.FontWeight(s.Bold),
							s.TextColor(colChromeMuted), s.Padding(8, 4, 0, 2))
						for _, row := range filtered {
							a.kbRowEl(row)
						}
					}
					if len(filteredEditor) > 0 {
						ui.Text("Editor").Style(s.FontSize(12), s.FontWeight(s.Bold),
							s.TextColor(colChromeMuted), s.Padding(8, 4, 0, 2))
						for _, row := range filteredEditor {
							a.kbEditorRowEl(row)
						}
					}
					if len(filtered) == 0 && len(filteredEditor) == 0 {
						ui.Text("No matching commands").Style(mutedText, s.Padding(0, 10, 0, 4))
					}
				})
			})
		})
		ui.Column().Style(s.Gap(2)).Children(func() {
			path := keybindingsPath()
			if path == "" {
				ui.Text("keybindings.json: not enabled (no settings file path)").
					Style(s.FontSize(11), s.TextColor(colChromeMuted))
			} else {
				ui.Text("keybindings.json: "+path).
					Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true))
			}
			ui.Text(func() string {
				_ = a.kbReloadVer.Get()
				return fmt.Sprintf("%d unrecognized rows kept but inactive · %d two-part app rows not registered · %d editor bindings in keybindings.json",
					a.kbModel.UnrecognizedCount, a.kbModel.AppTwoCount, a.kbModel.EditorCount)
			}).Style(s.FontSize(11), s.TextColor(colChromeMuted))
			ui.Text("Changes made here apply immediately. Edits made directly in keybindings.json take effect after restarting the app (hot reload is deferred).").
				Style(s.FontSize(11), s.TextColor(colChromeMuted))
		})
	})
}
func (a *App) kbRowEl(row kbCommandRow) {
	cmd, sig := row.Cmd, a.kbRecSig(row.Cmd.ID)
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(cmd.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(cmd.ID).Style(s.FontSize(11), s.TextColor(colChromeMuted),
					s.Font("monospace"), s.SingleLine(true))
			})
			switch {
			case cmd.EditorHandled:
				ui.Text("Handled natively by the editor").Style(s.FontSize(11), s.TextColor(colChromeMuted))
			case row.TwoPart:
				ui.Text("Two-part binding not registered (framework limitation)").
					Style(s.FontSize(11), s.TextColor(colChromeMuted))
			}
		})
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
		}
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
		if row.Conflict != nil {
			ui.Icon(iconWarning).Style(s.Width(16), s.Height(16), s.TextColor(colWarning)).
				Tooltip(kbConflictTooltip(row.Conflict))
		}
		if row.Source != kbSrcDefault && !cmd.EditorHandled {
			ui.Button("Reset").Style(styleBoxButton).
				Label(cmd.Title + " reset").
				Tooltip("Remove this command's rows from keybindings.json").
				OnClick(func() { a.kbResetRow(cmd.ID) })
		}
	})
}

// kbEditorRowEl renders one Editor-group row, isomorphic to
// kbRowEl: title + canonical editor.* ID, the first-key recorder,
// the source pill, the conflict marker, and Reset for non-default
// rows (resetUserKeybinding deletes the command's user rows,
// restoring the default — a "-editor.<name>" unbind row resets the
// same way). Two-part rows note that recording replaces only the
// first key; the second key is kept (editorRecordingParts).
func (a *App) kbEditorRowEl(row editorKbRow) {
	sig := a.kbRecSig(row.ID)
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl), s.Hover(s.Background(colChromeHover))).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(row.ID).Style(s.FontSize(11), s.TextColor(colChromeMuted),
					s.Font("monospace"), s.SingleLine(true))
			})
			if len(row.DefaultParts) == 2 || len(row.Parts) == 2 {
				ui.Text("Two-part chord: recording replaces only the first key").
					Style(s.FontSize(11), s.TextColor(colChromeMuted))
			}
		})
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
		rec.Style(s.Width(168), s.Height(28), s.Radius(radiusControl),
			s.BorderWidth(0), s.Background(colInputBG))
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
		if row.Conflict != nil {
			ui.Icon(iconWarning).Style(s.Width(16), s.Height(16), s.TextColor(colWarning)).
				Tooltip(kbConflictTooltip(row.Conflict))
		}
		if row.Source != kbSrcDefault {
			ui.Button("Reset").Style(styleBoxButton).
				Label(row.Title + " reset").
				Tooltip("Remove this command's rows from keybindings.json").
				OnClick(func() { a.kbResetRow(row.ID) })
		}
	})
}

func kbSourceTooltip(src kbRowSource) string {
	switch src {
	case kbSrcUser:
		return "Customized in keybindings.json"
	case kbSrcUnbound:
		return "Removed in keybindings.json; the default chord is off"
	default:
		return "Default chord"
	}
}
