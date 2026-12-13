package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

// settings panel's chrome (scrim click-outside closes, global Esc

// iconWarning is the conflict marker: a triangle with "!" in the
// same 1.8-stroke line set as icons.go.
var iconWarning = iconSVG(
	`<path d="M12 3.5 21.5 20h-19Z" fill="none" ` + inkRound + `/>` +
		`<path d="M12 10v4" fill="none" ` + inkRound + `/>` +
		`<circle cx="12" cy="17" r="0.6" fill="#000"/>`)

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

// kbRowMatches reports whether row survives the search query:
// every query word must appear (case-folded substring) in the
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

func (a *App) kbViewSig() *ui.Signal[int] {
	if a.kbPageView == nil {
		a.kbPageView = ui.NewSignal(0)
	}
	return a.kbPageView
}

func (a *App) openKeybindingsPage() {
	// Mutually exclusive with the settings panel: opening the page
	if a.settingsOpen != nil && a.settingsOpen.Peek() {
		a.settingsOpen.Set(false)
	}
	a.kbPageQuery.Set("")
	a.kbViewSig().Set(0)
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

func (a *App) keybindingsPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(60),
		s.Justify(s.Center), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			s.Background(s.RGBA(0, 0, 0, 0.22))).AccessHidden(true).OnClick(func() { a.closeKeybindingsPage() })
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

func (a *App) kbUnifiedAll() []kbUnifiedRow {
	return kbUnifiedRows(a.buildKbRows(), a.buildEditorKbRows())
}

func (a *App) kbFilteredUnified() []kbUnifiedRow {
	words := matchWords(strings.TrimSpace(a.kbPageQuery.Get()))
	return kbFilterUnified(a.kbUnifiedAll(), words)
}

func (a *App) keybindingsCard() {
	// The card chrome (header, search field, footer) is built
	card := ui.Column().Style(
		s.Dynamic(func() s.Attr {
			return s.Of(s.Width(a.cardWidth(760, 32, 360)), s.Height(a.cardHeight(560, 32, 280)))
		}), s.Padding(12), s.Gap(8),
		s.Background(colOverlayBG), s.Radius(radiusCard), s.Cursor(s.CursorDefault),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}))
	card.Role(ui.RoleDialog).Label("Keyboard Shortcuts")
	card.OverlayShortcut(0, ui.KeyEscape, func() { a.closeKeybindingsPage() })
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
			field.Label("Search commands")
			field.Ref(&a.kbPageInputEl)
			search := field.Style(s.Width(240), s.Height(28), s.Radius(radiusControl),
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
				filtered, filteredEditor := a.kbFilteredRows()
				return fmt.Sprintf("%d commands", len(filtered)+len(filteredEditor))
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted))
			ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
				FocusRing(false).Label("Close Keyboard Shortcuts").Tooltip("Close Keyboard Shortcuts").OnClick(func() { a.closeKeybindingsPage() })
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			seg := ui.Segmented(a.kbViewSig(), "By Command", "By Key")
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
		ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					_ = a.kbReloadVer.Get() // rebuild when the model reload lands
					view := a.kbViewSig().Get()
					filtered := a.kbFilteredUnified()
					if len(filtered) == 0 {
						q := strings.TrimSpace(a.kbPageQuery.Get())
						msg := "No shortcuts match"
						if q != "" {
							msg = fmt.Sprintf("No shortcuts match %q", q)
						}
						ui.Text(msg).Style(mutedText, s.Padding(0, 10, 0, 4))
						ui.Button("Clear Search").Style(styleBoxButton).
							Label("Clear Search").Tooltip("Clear the search").
							OnClick(func() { a.kbPageQuery.Set("") })
						return
					}
					if view == 1 {
						assigned, unassigned := kbByKeyRows(filtered)
						for _, row := range assigned {
							a.kbByKeyRowEl(row)
						}
						if len(unassigned) > 0 {
							ui.Text("Unassigned").Style(s.FontSize(12), s.FontWeight(s.Bold),
								s.TextColor(colChromeMuted), s.Padding(8, 4, 0, 2))
							for _, row := range unassigned {
								a.kbByKeyRowEl(row)
							}
						}
						return
					}
					for _, g := range kbGroupByCategory(filtered) {
						ui.Text(g.Category).Style(s.FontSize(12), s.FontWeight(s.Bold),
							s.TextColor(colChromeMuted), s.Padding(8, 4, 0, 2))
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
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				_ = a.kbReloadVer.Get()
				c := kbCounts(a.kbUnifiedAll())
				return fmt.Sprintf("%d commands · %d custom · %d conflicts", c.Total, c.Custom, c.Conflicts)
			}).Style(s.FontSize(12), s.TextColor(colChromeMuted), s.Grow(1), s.SingleLine(true))
			ui.Dynamic(func() {
				_ = a.kbReloadVer.Get()
				btn := ui.Button("Reset All…").Style(styleBoxButton).
					Label("Reset All").Tooltip("Remove every custom shortcut from keybindings.json").
					OnClick(func() { a.kbResetAll() })
				if !a.kbHasOverrides() {
					btn.Disabled(true)
				}
			})
			ui.Button("Close").Style(styleBoxButton).
				Label("Close").Tooltip("Close Keyboard Shortcuts").
				OnClick(func() { a.closeKeybindingsPage() })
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
func (a *App) kbRowEl(row kbCommandRow, uni kbUnifiedRow) {
	cmd := row.Cmd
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
		a.kbAppRecorderEl(row, uni)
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
		a.kbConflictEl(uni)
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
func (a *App) kbEditorRowEl(row editorKbRow, uni kbUnifiedRow) {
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
		a.kbEditorRecorderEl(row, uni)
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
		a.kbConflictEl(uni)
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
