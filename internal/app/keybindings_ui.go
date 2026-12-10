package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keyboard Shortcuts page (B3): a centered overlay card in the
// settings panel's chrome (scrim click-outside closes, global Esc
// via escShortcutOccupancy, focus returns to the editor on close).
// It lists the application command group — every registry command —
// with its effective chord derived from the B2 model (kbModel):
// a user AppSingle/Editor row wins, else a "-cmd" remove row means
// unbound, else the registry default. Editor-class rows and
// unrecognized rows are never edited here; the footer counts them.
// Recording goes through ui.ShortcutRecorder (single chord only);
// a captured chord is written back with setUserKeybinding and
// re-applied with requestKeybindingsReload. Two-part app chords
// stay unregistered (framework limitation, B2 spike §1) and are
// only noted on their row.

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
	if a.editorEl.Valid() {
		a.editorEl.Focus()
	}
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
			return fmt.Errorf("Escape closes panels and cannot be a shortcut")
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
				return fmt.Errorf("Used by %s", row.Cmd.Title)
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
		ui.Dynamic(func() { a.keybindingsCard() })
	})
}

func (a *App) keybindingsCard() {
	_ = a.kbReloadVer.Get() // rebuild when the model reload lands
	// kbRecordingID is deliberately NOT read here: rebuilding the
	// card on record start would unmount the live recorder.
	query := strings.TrimSpace(a.kbPageQuery.Get())
	words := matchWords(query)
	all := a.buildKbRows()
	filtered := make([]kbCommandRow, 0, len(all))
	for _, r := range all {
		if kbRowMatches(r, words) {
			filtered = append(filtered, r)
		}
	}

	// 760x560: narrower/shorter than the settings card (880x600) —
	// the content is one scrolling list column, so the width only
	// needs title+ID, the 168px recorder, pill, warning and Reset.
	card := ui.Column().Style(s.Width(760), s.Height(560), s.Padding(12), s.Gap(8),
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
			search.Focus()
			search.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape {
					a.closeKeybindingsPage()
					return true
				}
				return false
			})
			ui.Text(fmt.Sprintf("%d commands", len(filtered))).
				Style(s.FontSize(12), s.TextColor(colChromeMuted))
			ui.Button("×").Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(radiusControl),
				s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
				s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeMuted)).
				FocusRing(false).OnClick(func() { a.closeKeybindingsPage() })
		})
		ui.ScrollView().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, row := range filtered {
					a.kbRowEl(row)
				}
				if len(filtered) == 0 {
					ui.Text("No matching commands").Style(mutedText, s.Padding(0, 10, 0, 4))
				}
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
			ui.Text(fmt.Sprintf("%d unrecognized rows kept but inactive · %d two-part app rows not registered · %d editor bindings in keybindings.json are not edited here",
				a.kbModel.UnrecognizedCount, a.kbModel.AppTwoCount, a.kbModel.EditorCount)).
				Style(s.FontSize(11), s.TextColor(colChromeMuted))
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
