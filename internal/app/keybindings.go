package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/locales"
)

// keybindingFileEntry is one VS Code keybindings.json row. Args is
// parsed but deferred: registry commands take no arguments yet.
type keybindingFileEntry struct {
	Key     string          `json:"key"`
	Command string          `json:"command"`
	When    string          `json:"when,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
}

// resolvedKeybinding is a validated binding ready to register as a
// ui.Shortcut. Remove marks a "-command" unbind row.
type resolvedKeybinding struct {
	Mods      ui.Modifiers
	Key       ui.Key
	CommandID string
	Remove    bool
}

// keybindingsPath resolves keybindings.json like settingsPath does
func keybindingsPath() string {
	if p := os.Getenv("VSGO_KEYBINDINGS"); p != "" {
		return p
	}
	sp := settingsPath()
	if sp == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(sp), "keybindings.json")
}

// chordPart is one segment of a VS Code key ("ctrl+k" in "ctrl+k ctrl+s").
type chordPart struct {
	Mods ui.Modifiers
	Key  ui.Key
}

// parseKeybindingChord splits a VS Code key on whitespace into 1-2
func parseKeybindingChord(key string) ([]chordPart, bool) {
	fields := strings.Fields(key)
	if len(fields) == 0 || len(fields) > 2 {
		return nil, false
	}
	parts := make([]chordPart, 0, len(fields))
	for _, f := range fields {
		mods, k, ok := parseKeybindingKey(f)
		if !ok {
			return nil, false
		}
		parts = append(parts, chordPart{Mods: mods, Key: k})
	}
	return parts, true
}

// kbRowClass is the classification of one keybindings.json row.
type kbRowClass int

const (
	kbClassAppSingle    kbRowClass = iota // app cmd, 1 part: registered as ui.Shortcut (incl. "-cmd")
	kbClassAppTwo                         // app cmd, 2 parts: parsed/counted, never registered (spike §1)
	kbClassEditor                         // framework editor.* cmd, 1-2 parts (incl. "-cmd"): -> State.Bindings
	kbClassUnrecognized                   // when/args/unknown/>2 parts/parse failure: counted, never applied
)

// keybindingRow is one file row: index, verbatim raw bytes (for
// format-preserving write-back), decoded entry, class, parsed chord.
type keybindingRow struct {
	Index         int
	Raw           json.RawMessage
	Entry         keybindingFileEntry
	Class         kbRowClass
	Parts         []chordPart // nil when unrecognized
	Remove        bool        // command had a "-" prefix
	CommandID     string      // command without "-", as written
	EditorCommand editor.Command
	EditorName    string // framework name (String()) for editor rows
}

// keybindingModel is the parsed file: rows in file order plus counts.
type keybindingModel struct {
	Rows              []keybindingRow
	AppSingleCount    int
	AppTwoCount       int
	EditorCount       int
	UnrecognizedCount int
}

// editorFrameworkName resolves an editor.* ID to a framework editor
func editorFrameworkName(id string) (editor.Command, string, bool) {
	var name string
	switch {
	case strings.HasPrefix(id, "editor.action."):
		name = strings.TrimPrefix(id, "editor.action.")
	case strings.HasPrefix(id, "editor."):
		name = strings.TrimPrefix(id, "editor.")
	default:
		return editor.NoCommand, "", false
	}
	cmd, ok := editor.CommandNamed(name)
	if !ok || cmd == editor.NoCommand {
		return editor.NoCommand, "", false
	}
	return cmd, name, true
}

// canonicalEditorID is the one ID form for a framework editor command.
func canonicalEditorID(name string) string { return "editor." + name }

// classifyKeybindingRow: when/args -> unrecognized; bad/>2-part
func classifyKeybindingRow(e keybindingFileEntry, valid map[string]bool) (kbRowClass, []chordPart, string, bool, editor.Command, string) {
	if strings.TrimSpace(e.When) != "" || (len(e.Args) > 0 && string(e.Args) != "null") {
		return kbClassUnrecognized, nil, "", false, editor.NoCommand, ""
	}
	id := strings.TrimSpace(e.Command)
	remove := strings.HasPrefix(id, "-")
	id = strings.TrimSpace(strings.TrimPrefix(id, "-"))
	if id == "" {
		return kbClassUnrecognized, nil, "", false, editor.NoCommand, ""
	}
	parts, ok := parseKeybindingChord(e.Key)
	if !ok {
		return kbClassUnrecognized, nil, id, remove, editor.NoCommand, ""
	}
	if cmd, name, isEditor := editorFrameworkName(id); isEditor {
		return kbClassEditor, parts, id, remove, cmd, name
	}
	if valid[id] {
		if len(parts) == 2 {
			return kbClassAppTwo, parts, id, remove, editor.NoCommand, ""
		}
		return kbClassAppSingle, parts, id, remove, editor.NoCommand, ""
	}
	return kbClassUnrecognized, nil, id, remove, editor.NoCommand, ""
}

// parseKeybindingModel parses file bytes into the model, keeping
func parseKeybindingModel(data []byte, valid map[string]bool) (keybindingModel, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return keybindingModel{}, err
	}
	m := keybindingModel{Rows: make([]keybindingRow, 0, len(raws))}
	for i, raw := range raws {
		row := keybindingRow{Index: i, Raw: append(json.RawMessage(nil), raw...), Class: kbClassUnrecognized}
		var e keybindingFileEntry
		if err := json.Unmarshal(raw, &e); err == nil {
			row.Entry = e
			class, parts, id, remove, ecmd, ename := classifyKeybindingRow(e, valid)
			row.Class, row.Parts, row.CommandID, row.Remove = class, parts, id, remove
			row.EditorCommand, row.EditorName = ecmd, ename
		}
		switch row.Class {
		case kbClassAppSingle:
			m.AppSingleCount++
		case kbClassAppTwo:
			m.AppTwoCount++
		case kbClassEditor:
			m.EditorCount++
		default:
			m.UnrecognizedCount++
		}
		m.Rows = append(m.Rows, row)
	}
	return m, nil
}

// loadKeybindingModel reads+parses path. Missing file/empty path
func loadKeybindingModel(path string, valid map[string]bool) (keybindingModel, error) {
	if path == "" {
		return keybindingModel{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return keybindingModel{}, nil
		}
		return keybindingModel{}, err
	}
	return parseKeybindingModel(data, valid)
}

// parseKeybindingKey parses one VS Code chord ("ctrl+shift+p",
// "f12", "shift+alt+f") into framework modifiers and key. "ctrl"
func parseKeybindingKey(s string) (ui.Modifiers, ui.Key, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, " ") {
		return 0, 0, false
	}
	parts := strings.Split(strings.ToLower(s), "+")
	var mods ui.Modifiers
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "shift":
			mods |= ui.Shift
		case "alt", "option":
			mods |= ui.Alt
		case "meta", "cmd", "super", "win":
			mods |= ui.Super
		default:
			return 0, 0, false
		}
	}
	key, ok := keybindingKeyName(parts[len(parts)-1])
	return mods, key, ok
}

var keybindingNamedKeys = map[string]ui.Key{
	"enter": ui.KeyEnter, "return": ui.KeyEnter,
	"escape": ui.KeyEscape, "esc": ui.KeyEscape,
	"space": ui.KeySpace, "tab": ui.KeyTab,
	"backspace": ui.KeyBackspace,
	"delete":    ui.KeyDelete, "del": ui.KeyDelete,
	"insert": ui.KeyInsert,
	"home":   ui.KeyHome, "end": ui.KeyEnd,
	"pageup": ui.KeyPageUp, "pagedown": ui.KeyPageDown,
	"up": ui.KeyUp, "down": ui.KeyDown, "left": ui.KeyLeft, "right": ui.KeyRight,
	"minus": ui.KeyMinus, "-": ui.KeyMinus,
	"equal": ui.KeyEqual, "=": ui.KeyEqual,
	"comma": ui.KeyComma, ",": ui.KeyComma,
	"period": ui.KeyPeriod, ".": ui.KeyPeriod, "dot": ui.KeyPeriod,
	"slash": ui.KeySlash, "/": ui.KeySlash,
	"backslash": ui.KeyBackslash, "\\": ui.KeyBackslash,
	"semicolon": ui.KeySemicolon, ";": ui.KeySemicolon,
	"quote": ui.KeyQuote, "'": ui.KeyQuote,
	"bracketleft": ui.KeyBracketLeft, "[": ui.KeyBracketLeft,
	"bracketright": ui.KeyBracketRight, "]": ui.KeyBracketRight,
	"backquote": ui.KeyBackquote, "`": ui.KeyBackquote,
	"f1": ui.KeyF1, "f2": ui.KeyF2, "f3": ui.KeyF3, "f4": ui.KeyF4,
	"f5": ui.KeyF5, "f6": ui.KeyF6, "f7": ui.KeyF7, "f8": ui.KeyF8,
	"f9": ui.KeyF9, "f10": ui.KeyF10, "f11": ui.KeyF11, "f12": ui.KeyF12,
}

var (
	keybindingLetterKeys = []ui.Key{
		ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG,
		ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM, ui.KeyN,
		ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU,
		ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ,
	}
	keybindingDigitKeys = []ui.Key{
		ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4,
		ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9,
	}
)

func keybindingKeyName(name string) (ui.Key, bool) {
	if k, ok := keybindingNamedKeys[name]; ok {
		return k, true
	}
	if len(name) == 1 {
		if i := strings.IndexByte("abcdefghijklmnopqrstuvwxyz", name[0]); i >= 0 {
			return keybindingLetterKeys[i], true
		}
		if i := strings.IndexByte("0123456789", name[0]); i >= 0 {
			return keybindingDigitKeys[i], true
		}
	}
	return 0, false
}

// validCommandIDs is the app registry ID set for classification.
func (a *App) validCommandIDs() map[string]bool {
	valid := map[string]bool{}
	for _, c := range a.commandList() {
		valid[c.ID] = true
	}
	return valid
}

// reloadKeybindings re-reads keybindings.json and re-applies it:
// the new app single-chord rows (a "-cmd" row is itself an
func (a *App) reloadKeybindings() {
	m, err := loadKeybindingModel(keybindingsPath(), a.validCommandIDs())
	if err != nil {
		a.toastMsg(locales.ToastKeybindingsError(err.Error()))
		return
	}
	var entries []resolvedKeybinding
	for _, row := range m.Rows {
		if row.Class != kbClassAppSingle {
			continue
		}
		e := resolvedKeybinding{Mods: row.Parts[0].Mods, Key: row.Parts[0].Key, CommandID: row.CommandID, Remove: row.Remove}
		entries = append(entries, e)
		if e.Remove {
			ui.Shortcut(e.Mods, e.Key, func() {})
			continue
		}
		ui.Shortcut(e.Mods, e.Key, func() { a.runCommandByID(e.CommandID) })
	}
	a.keybinds = entries
	a.kbRegistered = append([]resolvedKeybinding(nil), entries...)
	a.kbModel = m
	a.keybindingUnrecognizedCount = m.UnrecognizedCount
	a.keybindingAppTwoCount = m.AppTwoCount
	a.keybindingEditorCount = m.EditorCount
	a.refreshEditorBindings()
}

// registerKeybindings is the first-call wrapper kept for the View
func (a *App) registerKeybindings() {
	if a.kbWatchWired {
		return
	}
	a.kbWatchWired = true
	ui.DynamicOn(func() int { return a.kbReloadVer.Get() }, func(int) {
		a.reloadKeybindings()
	})
}

// requestKeybindingsReload schedules a model re-read+re-register
func (a *App) requestKeybindingsReload() {
	if a.kbReloadVer == nil {
		return
	}
	a.kbReloadVer.Update(func(v int) int { return v + 1 })
}

// bindingFromParts builds an editor.Binding from 1-2 chord parts.
func bindingFromParts(parts []chordPart, cmd editor.Command) editor.Binding {
	b := editor.Binding{Mods: parts[0].Mods, Key: parts[0].Key, Command: cmd}
	if len(parts) == 2 {
		b.ThenMods, b.ThenKey = parts[1].Mods, parts[1].Key
	}
	return b
}

// partsOfBinding is bindingFromParts' inverse for a default binding.
func partsOfBinding(b editor.Binding) []chordPart {
	parts := []chordPart{{Mods: b.Mods, Key: b.Key}}
	if b.ThenKey != 0 {
		parts = append(parts, chordPart{Mods: b.ThenMods, Key: b.ThenKey})
	}
	return parts
}

func partsEqual(a, b []chordPart) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// reservedEditorBindings are the built-in editor reservations from
func reservedEditorBindings(goos string) []editor.Binding {
	out := []editor.Binding{{Mods: ui.Cmd, Key: ui.KeyP, Command: editor.NoCommand},
		{Mods: 0, Key: ui.KeyF8, Command: editor.NoCommand},
		{Mods: ui.Shift, Key: ui.KeyF8, Command: editor.NoCommand}}
	if goos != "darwin" {
		out = append(out, editor.Binding{Mods: ui.Alt, Key: ui.KeyZ, Command: editor.NoCommand})
	}
	return out
}

// translateEditorModel converts editor-class rows into the
// State.Bindings overlay (pure; goos only selects the Alt+Z
func translateEditorModel(rows []keybindingRow, goos string) []editor.Binding {
	defaults := editor.DefaultBindings()
	var out []editor.Binding
	claimed := map[string]bool{}
	for _, row := range rows {
		if row.Class != kbClassEditor {
			continue
		}
		claimed[chordMapKey(row.Parts)] = true
	}
	for _, rb := range reservedEditorBindings(goos) {
		if !claimed[chordMapKey(partsOfBinding(rb))] {
			out = append(out, rb)
		}
	}
	unbound := map[string]bool{}
	for _, row := range rows {
		if row.Class != kbClassEditor {
			continue
		}
		if row.Remove {
			out = append(out, bindingFromParts(row.Parts, editor.NoCommand))
			continue
		}
		out = append(out, bindingFromParts(row.Parts, row.EditorCommand))
		for _, def := range defaults {
			if def.Command != row.EditorCommand {
				continue
			}
			dp := partsOfBinding(def)
			if partsEqual(dp, row.Parts) {
				continue
			}
			k := chordMapKey(dp)
			if unbound[k] || claimed[k] {
				continue
			}
			unbound[k] = true
			out = append(out, bindingFromParts(dp, editor.NoCommand))
		}
	}
	return out
}

// chordMapKey normalizes a parsed chord for map grouping.
func chordMapKey(parts []chordPart) string {
	var sb strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&sb, "%d:%d ", int(p.Mods), int(p.Key))
	}
	return sb.String()
}

// chordDisplay renders a normalized chord for B3/conflict output.
func chordDisplay(parts []chordPart) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = ui.ShortcutText(p.Mods, p.Key)
	}
	return strings.Join(texts, " ")
}

// editorBindings is the current overlay for a doc's State.
func (a *App) editorBindings() []editor.Binding {
	return translateEditorModel(a.kbModel.Rows, runtime.GOOS)
}

// refreshEditorBindings reassigns the overlay on every open doc
func (a *App) refreshEditorBindings() {
	bindings := a.editorBindings()
	if a.bufs != nil {
		for _, d := range a.bufs.Docs() {
			a.forEachEditorState(d, func(st *editor.State) {
				st.Bindings = bindings
			})
		}
	}
	walkGroups(a.layout, func(g *editorGroup) {
		for _, ds := range g.Diffs {
			if ds != nil {
				ds.Bindings = bindings
			}
		}
	})
}

// readKeybindingRaws reads path as raw rows. A missing file yields
func readKeybindingRaws(path string) ([]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return nil, err
	}
	return raws, nil
}

// writeKeybindingRaws writes rows as a JSON array, splicing each
func writeKeybindingRaws(path string, rows []json.RawMessage) error {
	var sb strings.Builder
	if len(rows) == 0 {
		sb.WriteString("[]\n")
	} else {
		sb.WriteString("[\n")
		for i, raw := range rows {
			if i > 0 {
				sb.WriteString(",\n")
			}
			sb.WriteString("\t")
			sb.WriteString(strings.TrimSpace(string(raw)))
		}
		sb.WriteString("\n]\n")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(sb.String()), 0o644)
}

// resolveKeybindingTarget canonicalizes a write-back target ID:
// framework editor commands become "editor.<name>" (the
func (a *App) resolveKeybindingTarget(cmdID string) (canonical string, isEditor bool, err error) {
	cmdID = strings.TrimSpace(cmdID)
	if cmdID == "" || strings.HasPrefix(cmdID, "-") {
		return "", false, fmt.Errorf("invalid command ID %q", cmdID)
	}
	if _, name, ok := editorFrameworkName(cmdID); ok {
		return canonicalEditorID(name), true, nil
	}
	if a.validCommandIDs()[cmdID] {
		return cmdID, false, nil
	}
	return "", false, fmt.Errorf("unknown command %q", cmdID)
}

// rowBelongsTo reports whether a classified row is a user row of
// the canonical target: recognized app/editor rows (including
func rowBelongsTo(row keybindingRow, canonical string) bool {
	if row.Class == kbClassUnrecognized {
		return false
	}
	if row.Class == kbClassEditor {
		return canonicalEditorID(row.EditorName) == canonical
	}
	return row.CommandID == canonical
}

// filterKeybindingRaws drops rows belonging to canonical from the
// raw list, keeping every survivor byte-identical and in order.
func (a *App) filterKeybindingRaws(raws []json.RawMessage, canonical string) ([]json.RawMessage, error) {
	data, err := json.Marshal(raws)
	if len(raws) == 0 {
		data = []byte("[]")
	}
	if err != nil {
		return nil, err
	}
	m, err := parseKeybindingModel(data, a.validCommandIDs())
	if err != nil {
		return nil, err
	}
	if len(m.Rows) != len(raws) {
		return nil, fmt.Errorf("keybindings.json: row count mismatch")
	}
	out := make([]json.RawMessage, 0, len(raws))
	for i, raw := range raws {
		if rowBelongsTo(m.Rows[i], canonical) {
			continue
		}
		out = append(out, raw)
	}
	return out, nil
}

func newKeybindingRowRaw(key, command string) (json.RawMessage, error) {
	return json.Marshal(keybindingFileEntry{Key: key, Command: command})
}

// setUserKeybinding replaces all of a command's user rows with one
func (a *App) setUserKeybinding(cmdID, chord string) error {
	path := keybindingsPath()
	if path == "" {
		return fmt.Errorf("keybindings.json path unavailable (settings disabled)")
	}
	canonical, _, err := a.resolveKeybindingTarget(cmdID)
	if err != nil {
		return err
	}
	if _, ok := parseKeybindingChord(chord); !ok {
		return fmt.Errorf("unparsable keybinding chord %q", chord)
	}
	raws, err := readKeybindingRaws(path)
	if err != nil {
		return err
	}
	raws, err = a.filterKeybindingRaws(raws, canonical)
	if err != nil {
		return err
	}
	raw, err := newKeybindingRowRaw(strings.TrimSpace(chord), canonical)
	if err != nil {
		return err
	}
	return writeKeybindingRaws(path, append(raws, raw))
}

// resetUserKeybinding deletes a command's user rows (custom
// chords and "-cmd" unbinds alike) and appends nothing: with no
func (a *App) resetUserKeybinding(cmdID string) error {
	path := keybindingsPath()
	if path == "" {
		return fmt.Errorf("keybindings.json path unavailable (settings disabled)")
	}
	canonical, _, err := a.resolveKeybindingTarget(cmdID)
	if err != nil {
		return err
	}
	raws, err := readKeybindingRaws(path)
	if err != nil {
		return err
	}
	raws, err = a.filterKeybindingRaws(raws, canonical)
	if err != nil {
		return err
	}
	return writeKeybindingRaws(path, raws)
}

// renderChord renders parsed parts back to a VS Code key string
func renderChord(parts []chordPart) string {
	segs := make([]string, 0, len(parts))
	for _, p := range parts {
		name, ok := canonicalKeyName(p.Key)
		if !ok {
			return ""
		}
		var seg []string
		if p.Mods&ui.Ctrl != 0 {
			seg = append(seg, "ctrl")
		}
		if p.Mods&ui.Super != 0 {
			seg = append(seg, "cmd")
		}
		if p.Mods&ui.Alt != 0 {
			seg = append(seg, "alt")
		}
		if p.Mods&ui.Shift != 0 {
			seg = append(seg, "shift")
		}
		seg = append(seg, name)
		segs = append(segs, strings.Join(seg, "+"))
	}
	return strings.Join(segs, " ")
}

var canonicalKeyNames = map[ui.Key]string{
	ui.KeyEnter: "enter", ui.KeyEscape: "escape", ui.KeySpace: "space",
	ui.KeyTab: "tab", ui.KeyBackspace: "backspace", ui.KeyDelete: "delete",
	ui.KeyInsert: "insert", ui.KeyHome: "home", ui.KeyEnd: "end",
	ui.KeyPageUp: "pageup", ui.KeyPageDown: "pagedown",
	ui.KeyUp: "up", ui.KeyDown: "down", ui.KeyLeft: "left", ui.KeyRight: "right",
	ui.KeyMinus: "minus", ui.KeyEqual: "equal", ui.KeyComma: "comma",
	ui.KeyPeriod: "period", ui.KeySlash: "slash", ui.KeyBackslash: "backslash",
	ui.KeySemicolon: "semicolon", ui.KeyQuote: "quote",
	ui.KeyBracketLeft: "bracketleft", ui.KeyBracketRight: "bracketright",
	ui.KeyBackquote: "backquote",
	ui.KeyF1:        "f1", ui.KeyF2: "f2", ui.KeyF3: "f3", ui.KeyF4: "f4",
	ui.KeyF5: "f5", ui.KeyF6: "f6", ui.KeyF7: "f7", ui.KeyF8: "f8",
	ui.KeyF9: "f9", ui.KeyF10: "f10", ui.KeyF11: "f11", ui.KeyF12: "f12",
}

func canonicalKeyName(k ui.Key) (string, bool) {
	if name, ok := canonicalKeyNames[k]; ok {
		return name, true
	}
	for i, lk := range keybindingLetterKeys {
		if lk == k {
			return string(rune('a' + i)), true
		}
	}
	for i, dk := range keybindingDigitKeys {
		if dk == k {
			return string(rune('0' + i)), true
		}
	}
	return "", false
}

// kbConflictKind is the conflict tier for one chord.
type kbConflictKind int

const (
	conflictTrue kbConflictKind = iota
	conflictEditorPriority
)

// kbConflictSource marks where a party's chord comes from.
type kbConflictSource string

const (
	kbSourceDefault       kbConflictSource = "default"       // registry default (loop-registered or EditorHandled)
	kbSourceUser          kbConflictSource = "user"          // current keybindings.json model row
	kbSourceEditorDefault kbConflictSource = "editorDefault" // editor.DefaultBindings()
	kbSourceEsc           kbConflictSource = "esc"           // escShortcutOccupancy() component
)

// keybindingConflictParty is one side of a chord conflict.
type keybindingConflictParty struct {
	ID         string
	Source     kbConflictSource
	EditorSide bool
	Remove     bool // user "-cmd" unbind row
}

// keybindingConflict is one occupied chord with ≥2 parties the
// rules below report. Chord is the display text (ShortcutText
type keybindingConflict struct {
	Chord   string
	Kind    kbConflictKind
	Parties []keybindingConflictParty
}

// keybindingConflicts builds the occupancy table from: registry
func (a *App) keybindingConflicts() []keybindingConflict {
	type group struct {
		parts   []chordPart
		parties []keybindingConflictParty
	}
	groups := map[string]*group{}
	order := []string{}
	add := func(parts []chordPart, p keybindingConflictParty) {
		k := chordMapKey(parts)
		g, ok := groups[k]
		if !ok {
			g = &group{parts: parts}
			groups[k] = g
			order = append(order, k)
		}
		for _, q := range g.parties {
			if q == p {
				return // exact duplicate party
			}
		}
		g.parties = append(g.parties, p)
	}
	for _, c := range a.commandList() {
		if c.DefaultKey == 0 {
			continue
		}
		add([]chordPart{{Mods: c.DefaultMods, Key: c.DefaultKey}}, keybindingConflictParty{ID: c.ID, Source: kbSourceDefault})
	}
	for _, e := range a.escShortcutOccupancy() {
		add([]chordPart{{Mods: e.Mods, Key: e.Key}}, keybindingConflictParty{ID: e.Owner, Source: kbSourceEsc})
	}
	for _, b := range editor.DefaultBindings() {
		name := b.Command.String()
		add(partsOfBinding(b), keybindingConflictParty{ID: canonicalEditorID(name), Source: kbSourceEditorDefault, EditorSide: true})
	}
	for _, row := range a.kbModel.Rows {
		switch row.Class {
		case kbClassAppSingle, kbClassAppTwo:
			add(row.Parts, keybindingConflictParty{ID: row.CommandID, Source: kbSourceUser, Remove: row.Remove})
		case kbClassEditor:
			add(row.Parts, keybindingConflictParty{ID: canonicalEditorID(row.EditorName), Source: kbSourceUser, EditorSide: true, Remove: row.Remove})
		}
	}
	var out []keybindingConflict
	for _, k := range order {
		g := groups[k]
		appIDs := map[string]bool{}
		allEsc := true
		hasEditor := false
		for _, p := range g.parties {
			if p.EditorSide {
				hasEditor = true
				continue
			}
			appIDs[p.ID] = true
			if p.Source != kbSourceEsc {
				allEsc = false
			}
		}
		var kind kbConflictKind
		switch {
		case len(appIDs) >= 2 && !allEsc:
			kind = conflictTrue
		case len(appIDs) == 1 && hasEditor:
			kind = conflictEditorPriority
		default:
			continue
		}
		out = append(out, keybindingConflict{Chord: chordDisplay(g.parts), Kind: kind, Parties: g.parties})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Chord < out[j].Chord })
	return out
}
