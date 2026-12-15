package app

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

// settings panel's chrome (scrim click-outside closes, global Esc

// iconWarning is the conflict marker: a triangle with "!" in the
// same 1.8-stroke line set as icons.go.
var (
	iconWarning = iconSVG(
		`<path d="M12 3.5 21.5 20h-19Z" fill="none" ` + inkRound + `/>` +
			`<path d="M12 10v4" fill="none" ` + inkRound + `/>` +
			`<circle cx="12" cy="17" r="0.6" fill="#000"/>`)
	iconKbReset = iconSVG(
		`<path d="M4 9h10a5 5 0 0 1 0 10H9" fill="none" ` + inkRound + `/>` +
			`<path d="M8 5 4 9l4 4" fill="none" ` + inkRound + `/>`)
	iconKbRemove = iconSVG(
		`<path d="M6 6l12 12M18 6 6 18" fill="none" ` + inkRound + `/>`)
)

// formatChordForFile renders one recorded chord as a VS Code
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

// Shared column widths for the header and every row view, so
// Command / Keybinding / Source stay aligned in wide and narrow cards.
const (
	kbKeyColW       = 236
	kbKeyColWNarrow = 176
	kbSrcColW       = 64
)

func (a *App) kbKeyColWidth() float32 {
	if a.windowNarrow() {
		return kbKeyColWNarrow
	}
	return kbKeyColW
}

// kbCommandRow is one page line derived from the registry + model.
type kbCommandRow struct {
	Cmd          Command
	Source       kbRowSource
	Parts        []chordPart // effective single/two-part chord; nil = none/unbound
	DisplayParts []chordPart // Parts, or the default chord when unbound (greyed keycaps)
	ChordText    string      // chordDisplay(Parts), "" when Parts nil
	Placeholder  string      // recorder placeholder: effective or default-off chord
	TwoPart      bool        // has an app two-part row (unregistered)
	Conflict     *keybindingConflict
}

// kbRecSig returns the recorder signal for cmdID, creating it idle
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
		row.DisplayParts = row.Parts
		if row.DisplayParts == nil && cmd.DefaultKey != 0 {
			row.DisplayParts = []chordPart{{Mods: cmd.DefaultMods, Key: cmd.DefaultKey}}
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

// command with its effective chord derived from the B2 model the
// same way kbCommandRow derives an app row's. DefaultParts is the
type editorKbRow struct {
	Cmd          editor.Command
	Name         string // framework name, e.g. "toggleSoftWrap"
	ID           string // canonical keybindings.json ID, "editor.toggleSoftWrap"
	Title        string
	Source       kbRowSource
	Parts        []chordPart // effective chord; nil = none/unbound
	ChordText    string
	DisplayParts []chordPart // Parts, or DefaultParts when unbound (greyed keycaps)
	Placeholder  string
	DefaultParts []chordPart
	Conflict     *keybindingConflict
}

// buildEditorKbRows derives every framework editor command's page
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
		row.DisplayParts = row.Parts
		if row.DisplayParts == nil {
			row.DisplayParts = row.DefaultParts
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

// editorDefaultSecondPart returns the second part of the command's
func editorDefaultSecondPart(cmd editor.Command) (chordPart, bool) {
	for _, b := range editor.DefaultBindings() {
		if b.Command == cmd && b.ThenKey != 0 {
			return partsOfBinding(b)[1], true
		}
	}
	return chordPart{}, false
}

// editorRecordingParts is the full chord a first-key recording on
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
func (a *App) kbCommitEditorRecording(row editorKbRow, sig *ui.Signal[ui.KeyShortcut]) {
	a.kbRecordingID.Set("")
	a.kbRecErrSig().Set("")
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
		a.toastError(locales.ToastKeyCannotBeShortcut())
		return
	}
	if err := a.setUserKeybinding(row.ID, chord); err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	a.requestKeybindingsReload()
}

func (a *App) kbViewSig() *ui.Signal[int] {
	if a.kbPageView == nil {
		a.kbPageView = ui.NewSignal(0)
	}
	return a.kbPageView
}

func (a *App) kbOnlyConflictsSig() *ui.Signal[bool] {
	if a.kbOnlyConflicts == nil {
		a.kbOnlyConflicts = ui.NewSignal(false)
	}
	return a.kbOnlyConflicts
}

func (a *App) kbSelSig() *ui.Signal[string] {
	if a.kbSelID == nil {
		a.kbSelID = ui.NewSignal("")
	}
	return a.kbSelID
}

func (a *App) kbRecErrSig() *ui.Signal[string] {
	if a.kbRecErr == nil {
		a.kbRecErr = ui.NewSignal("")
	}
	return a.kbRecErr
}

// kbStartRecording starts the native recorder for id (keyboard Enter
// on the selected row, or a click forwarded from the keycap overlay).
func (a *App) kbStartRecording(id string) {
	if id == "" {
		return
	}
	a.kbSelSig().Set(id)
	a.kbRecErrSig().Set("")
	if el, ok := a.kbRecEls[id]; ok && el != nil {
		el.Record()
		return
	}
	a.kbRecordingID.Set(id)
}

// kbMoveSel moves the keyboard selection through the filtered rows.
func (a *App) kbMoveSel(delta int) {
	rows := a.kbFilteredUnified()
	if len(rows) == 0 {
		return
	}
	idx := -1
	for i, r := range rows {
		if r.ID == a.kbSelSig().Peek() {
			idx = i
			break
		}
	}
	idx += delta
	if idx < 0 {
		idx = 0
	}
	if idx > len(rows)-1 {
		idx = len(rows) - 1
	}
	a.kbSelSig().Set(rows[idx].ID)
}

func (a *App) openKeybindingsPage() {
	// Mutually exclusive with the settings panel: opening the page
	if a.settingsOpen != nil && a.settingsOpen.Peek() {
		a.settingsOpen.Set(false)
	}
	a.kbPageQuery.Set("")
	a.kbViewSig().Set(0)
	a.kbOnlyConflictsSig().Set(false)
	a.kbSelSig().Set("")
	a.kbRecErrSig().Set("")
	a.kbRecordingID.Set("")
	a.kbPageOpen.Set(true)
}

func (a *App) closeKeybindingsPage() {
	a.kbPageOpen.Set(false)
	a.kbRecordingID.Set("")
	a.focusActiveEditor()
}

// kbConflictTooltip expands a conflict: the tier semantics plus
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
func (a *App) kbCommitRecording(cmdID string, sig *ui.Signal[ui.KeyShortcut]) {
	a.kbRecordingID.Set("")
	a.kbRecErrSig().Set("")
	v := sig.Peek()
	if v.IsZero() {
		return
	}
	sig.Set(ui.KeyShortcut{})
	chord := formatChordForFile(v.Mods, v.Key)
	if chord == "" {
		a.toastError(locales.ToastKeyCannotBeShortcut())
		return
	}
	if err := a.setUserKeybinding(cmdID, chord); err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	a.requestKeybindingsReload()
}

func (a *App) kbResetRow(cmdID string) {
	if err := a.resetUserKeybinding(cmdID); err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	a.requestKeybindingsReload()
}

// kbRemoveRow clears the user's binding for cmdID: a user (or two-part)
// row is deleted like Reset, returning the command to its default; a
// default-only command gains a "-cmd" unbind row so its chord turns off.
func (a *App) kbRemoveRow(cmdID string, src kbRowSource, defaultChord string) {
	if src == kbSrcUser || defaultChord == "" {
		a.kbResetRow(cmdID)
		return
	}
	path := keybindingsPath()
	if path == "" {
		a.toastError(locales.ToastKeybindingsError("keybindings.json path unavailable (settings disabled)"))
		return
	}
	canonical, _, err := a.resolveKeybindingTarget(cmdID)
	if err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	raws, err := readKeybindingRaws(path)
	if err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	raws, err = a.filterKeybindingRaws(raws, canonical)
	if err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	chords := []string{defaultChord}
	if cmd, _, ok := editorFrameworkName(canonical); ok {
		chords = chords[:0]
		seen := map[string]bool{}
		for _, b := range editor.DefaultBindings() {
			if b.Command != cmd {
				continue
			}
			if c := renderChord(partsOfBinding(b)); c != "" && !seen[c] {
				seen[c] = true
				chords = append(chords, c)
			}
		}
		if len(chords) == 0 {
			chords = append(chords, defaultChord)
		}
	}
	for _, chord := range chords {
		raw, err := newKeybindingRowRaw(chord, "-"+canonical)
		if err != nil {
			a.toastError(locales.ToastKeybindingsError(err.Error()))
			return
		}
		raws = append(raws, raw)
	}
	if err := writeKeybindingRaws(path, raws); err != nil {
		a.toastError(locales.ToastKeybindingsError(err.Error()))
		return
	}
	a.requestKeybindingsReload()
}

func (a *App) keybindingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(60),
		s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.RGBA(0, 0, 0, 0.22))).AccessHidden(true).OnClick(func() { a.closeKeybindingsPage() })
		a.keybindingsCard()
	})
}

func (a *App) kbUnifiedAll() []kbUnifiedRow {
	return kbUnifiedRows(a.buildKbRows(), a.buildEditorKbRows())
}

func (a *App) kbFilteredUnified() []kbUnifiedRow {
	words := matchWords(strings.TrimSpace(a.kbPageQuery.Get()))
	rows := kbFilterUnified(a.kbUnifiedAll(), words)
	if a.kbOnlyConflictsSig().Get() {
		var out []kbUnifiedRow
		for _, r := range rows {
			if r.conflicted() {
				out = append(out, r)
			}
		}
		rows = out
	}
	return rows
}

// kbColumnHeaderEl is the Command / Keybinding / Source column header,
// aligned with the row columns by the shared widths.
func (a *App) kbColumnHeaderEl() {
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 4), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(locales.KeybindingsColCommand()).Style(s.FontSize(12), s.FontWeight(s.Bold),
			s.TextColor(colChromeMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		ui.Text(locales.KeybindingsColKeybinding()).Style(s.FontSize(12), s.FontWeight(s.Bold),
			s.TextColor(colChromeMuted), s.Width(func() float32 { return a.kbKeyColWidth() }), s.SingleLine(true))
		ui.Row().Style(s.Width(kbSrcColW), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			ui.Text(locales.KeybindingsColSource()).Style(s.FontSize(12), s.FontWeight(s.Bold),
				s.TextColor(colChromeMuted), s.SingleLine(true))
		})
	})
}

func (a *App) keybindingsCard() {
	// The card chrome (header, search field, footer) is built once;
	// card horizontal padding (12) + inner row padding (4) gives one
	// consistent 16px inset across header, table columns, and footer.
	card := ui.Column().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(a.cardWidth(840, 32, 360)), s.Height(a.cardHeight(560, 32, 280)))
		}), s.Padding(16, 12), s.Gap(8), s.Align(s.Stretch),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
	card.Role(ui.RoleDialog).Label(locales.KeybindingsTitle())
	card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeKeybindingsPage() })
	card.OnKey(func(k ui.KeyEvent) bool {
		if a.kbRecordingID.Peek() != "" {
			return false // the recorder field owns Esc and capture keys
		}
		switch k.Key {
		case ui.KeyEscape:
			if k.Mods == 0 {
				a.closeKeybindingsPage()
				return true
			}
		case ui.KeyUp:
			a.kbMoveSel(-1)
			return true
		case ui.KeyDown:
			a.kbMoveSel(1)
			return true
		case ui.KeyEnter:
			if id := a.kbSelSig().Peek(); id != "" {
				a.kbStartRecording(id)
				return true
			}
			if rows := a.kbFilteredUnified(); len(rows) > 0 {
				a.kbStartRecording(rows[0].ID)
				return true
			}
		}
		return false
	})
	card.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 4), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(locales.KeybindingsTitle()).Style(s.FontSize(16), s.FontWeight(s.Bold),
				s.TextColor(colChromeText), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			field := ui.SearchField(a.kbPageQuery)
			field.Placeholder(locales.KeybindingsSearchPlaceholder())
			field.Label(locales.KeybindingsSearchPlaceholder())
			field.Ref(&a.kbPageInputEl)
			search := field.Style(
				s.Width(func() float32 {
					if a.windowNarrow() {
						return 160
					}
					return 240
				}), s.Height(28), s.Radius(radiusControl),
				s.BorderWidth(0), s.Background(colInputBG))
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
				return locales.KeybindingsCommandsCount(strconv.Itoa(len(a.kbFilteredUnified())))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true))
			ui.Button("×").Style(s.Width(28), s.Height(28), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.FontSize(14), s.TextColor(colChromeMuted),
				s.Justify(s.Center), s.Align(s.Center)).
				FocusRing(false).Label("Close Keyboard Shortcuts").Tooltip("Close Keyboard Shortcuts").OnClick(func() { a.closeKeybindingsPage() })
		})
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 4), s.Gap(8), s.Align(s.Center)).Children(func() {
			seg := ui.Segmented(a.kbViewSig(), locales.KeybindingsViewByCommand(), locales.KeybindingsViewByKey())
			seg.Label("Keyboard Shortcuts view")
			seg.FillEqually()
			seg.Style(s.Height(30), s.Padding(3), s.Gap(3), s.Radius(15),
				s.BorderWidth(0), s.Background(colButtonHover), s.Cursor(s.CursorDefault), s.Width(240))
			for i := range 2 {
				seg.Choice(i).Style(s.Radius(12), s.Padding(0, 12), s.BorderWidth(0),
					s.Background(s.Transparent), s.Cursor(s.CursorPointer),
					s.FontSize(13), s.TextColor(colChromeMuted),
					s.Hover(s.Background(colChromeHover)),
					s.Pressed(s.Background(colChromePressed)),
					s.Checked(s.Background(colEditorBG), s.TextColor(colChromeText),
						s.FontWeight(s.Semibold)))
			}
		})
		a.kbColumnHeaderEl()
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Align(s.Stretch)).Children(func() {
					ui.Dynamic(func() {
						_ = a.kbReloadVer.Get() // rebuild when the model reload lands
						view := a.kbViewSig().Get()
						filtered := a.kbFilteredUnified()
						if len(filtered) == 0 {
							q := strings.TrimSpace(a.kbPageQuery.Get())
							msg := locales.KeybindingsNoMatch()
							if q != "" {
								msg = fmt.Sprintf("%s %q", locales.KeybindingsNoMatch(), q)
							}
							ui.Text(msg).Style(mutedText, s.Padding(10, 4, 4, 4))
							ui.Row().Style(s.Padding(0, 4)).Children(func() {
								ui.Button(locales.KeybindingsClearSearch()).Style(styleBoxButton).
									Label(locales.KeybindingsClearSearch()).Tooltip(locales.KeybindingsClearSearch()).
									OnClick(func() {
										a.kbPageQuery.Set("")
										a.kbOnlyConflictsSig().Set(false)
									})
							})
							return
						}
						if view == 1 {
							assigned, unassigned := kbByKeyRows(filtered)
							for _, row := range assigned {
								a.kbByKeyRowEl(row)
							}
							if len(unassigned) > 0 {
								ui.Text(locales.KeybindingsUnassigned()).Style(s.FontSize(12), s.FontWeight(s.Bold),
									s.TextColor(colChromeMuted), s.Padding(8, 4, 2, 4))
								for _, row := range unassigned {
									a.kbByKeyRowEl(row)
								}
							}
							return
						}
						for _, g := range kbGroupByCategory(filtered) {
							ui.Text(g.Category).Style(s.FontSize(12), s.FontWeight(s.Bold),
								s.TextColor(colChromeMuted), s.Padding(8, 4, 2, 4))
							for _, row := range g.Rows {
								if row.IsEditor {
									a.kbEditorRowEl(row.Ed, row)
								} else {
									a.kbRowEl(row.App, row)
								}
							}
						}
					})
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 4), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				_ = a.kbReloadVer.Get()
				c := kbCounts(a.kbUnifiedAll())
				return locales.KeybindingsFooterCounts(strconv.Itoa(c.Total), strconv.Itoa(c.Custom))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.SingleLine(true)).Label("kb-footer-counts")
			ui.Dynamic(func() {
				_ = a.kbReloadVer.Get()
				on := a.kbOnlyConflictsSig().Get()
				c := kbCounts(a.kbUnifiedAll())
				label := locales.KeybindingsConflictsCount(strconv.Itoa(c.Conflicts))
				btn := ui.Button(label).Style(styleBoxButton, s.Height(28), s.Padding(0, 10), s.FontSize(12)).
					Label(label).Tooltip("Show only conflicting shortcuts").
					OnClick(func() { a.kbOnlyConflictsSig().Set(!a.kbOnlyConflictsSig().Peek()) })
				if on {
					btn.Style(s.Background(colChromePressed), s.TextColor(colChromeText))
					btn.Tooltip("Show all shortcuts")
				}
				if c.Conflicts == 0 {
					btn.Disabled(true)
				}
			})
			ui.Row().Style(s.Grow(1))
			kbPath := keybindingsPath()
			openJSON := ui.Button(locales.KeybindingsOpenJson()).Style(styleBoxButton, s.Height(28)).
				Label("Open keybindings.json").
				Tooltip(func() string {
					if kbPath == "" {
						return "keybindings.json unavailable"
					}
					return kbPath
				}).
				OnClick(func() { a.openKeybindingsFile() })
			if kbPath == "" {
				openJSON.Disabled(true)
			}
			ui.Dynamic(func() {
				_ = a.kbReloadVer.Get()
				btn := ui.Button(locales.KeybindingsResetAll()).Style(styleBoxButton, s.Height(28)).
					Label("Reset All").Tooltip("Remove every custom shortcut from keybindings.json").
					OnClick(func() { a.kbResetAll() })
				if !a.kbHasOverrides() {
					btn.Disabled(true)
				}
			})
			ui.Button(locales.KeybindingsClose()).Style(styleBoxButton, s.Height(28)).
				Label("Close").Tooltip("Close Keyboard Shortcuts").
				OnClick(func() { a.closeKeybindingsPage() })
		})
		ui.Dynamic(func() {
			_ = a.kbReloadVer.Get()
			msg := kbDiagnosticSummary(a.kbModel.UnrecognizedCount, a.kbModel.AppTwoCount)
			if msg == "" {
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 4)).Children(func() {
				ui.Text(msg).Style(s.FontSize(11), s.TextColor(colWarning), s.SingleLine(true))
			})
		})
	})
}

func kbDiagnosticSummary(unrec, twoPart int) string {
	var parts []string
	if unrec > 0 {
		parts = append(parts, fmt.Sprintf("%d unrecognized", unrec))
	}
	if twoPart > 0 {
		parts = append(parts, fmt.Sprintf("%d unsupported two-part", twoPart))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ") + " in keybindings.json"
}

func (a *App) kbRowShell(id string, children func()) {
	row := ui.Row().Group().Style(s.Width(s.Fill), s.Padding(6, 4), s.Gap(10), s.Align(s.Center),
		s.Radius(radiusControl),
		s.Dynamic(func() s.Attr {
			if a.kbSelSig().Get() == id {
				return s.Of(s.Background(colSelection))
			}
			return s.Of(s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)))
		}))
	row.Label("kb-row:" + id)
	row.OnClick(func() { a.kbSelSig().Set(id) })
	row.Children(children)
}

func (a *App) kbRowEl(row kbCommandRow, uni kbUnifiedRow) {
	cmd := row.Cmd
	defaultChord := ""
	if cmd.DefaultKey != 0 {
		defaultChord = renderChord([]chordPart{{Mods: cmd.DefaultMods, Key: cmd.DefaultKey}})
	}
	a.kbRowShell(cmd.ID, func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(cmd.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				a.kbConflictBadgeEl(uni)
			})
			ui.Text(cmd.ID).Style(s.FontSize(12), s.TextColor(colChromeMuted),
				s.Font("monospace"), s.SingleLine(true))
			switch {
			case cmd.EditorHandled:
				ui.Text(locales.KeybindingsBuiltinNote()).Style(s.FontSize(11), s.TextColor(colChromeMuted))
			case row.TwoPart:
				ui.Text(locales.KeybindingsTwopartUnsupported()).
					Style(s.FontSize(11), s.TextColor(colChromeMuted))
			}
		})
		a.kbAppRecorderEl(row, uni, defaultChord)
		a.kbSourcePillEl(cmd.ID, row.Source)
	})
}

// kbEditorRowEl renders one Editor-group row, isomorphic to
// kbRowEl: title + canonical editor.* ID, the first-key recorder,
func (a *App) kbEditorRowEl(row editorKbRow, uni kbUnifiedRow) {
	a.kbRowShell(row.ID, func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(row.Title).Style(s.FontSize(13), s.TextColor(colChromeText),
					s.FontWeight(s.Medium), s.SingleLine(true))
				a.kbConflictBadgeEl(uni)
			})
			ui.Text(row.ID).Style(s.FontSize(12), s.TextColor(colChromeMuted),
				s.Font("monospace"), s.SingleLine(true))
			if len(row.DefaultParts) == 2 || len(row.Parts) == 2 {
				ui.Text(locales.KeybindingsTwopartFirstKey()).
					Style(s.FontSize(11), s.TextColor(colChromeMuted))
			}
		})
		a.kbEditorRecorderEl(row, uni)
		a.kbSourcePillEl(row.ID, row.Source)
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
