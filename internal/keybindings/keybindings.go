// Package keybindings is the pure, UI-free keybindings.json model:
// entry schema, format-preserving raw array I/O, token parsing, and
// conflict classification.
package keybindings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FileEntry is one VS Code keybindings.json row.
type FileEntry struct {
	Key     string          `json:"key"`
	Command string          `json:"command"`
	When    string          `json:"when,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
}

// ConflictKind is the conflict tier for one chord.
type ConflictKind int

const (
	ConflictTrue ConflictKind = iota
	ConflictEditorPriority
)

// ConflictSource marks where a party's chord comes from.
type ConflictSource string

const (
	SourceDefault       ConflictSource = "default"
	SourceUser          ConflictSource = "user"
	SourceEditorDefault ConflictSource = "editorDefault"
	SourceEsc           ConflictSource = "esc"
)

// ConflictParty is one side of a chord conflict.
type ConflictParty struct {
	ID         string
	Source     ConflictSource
	EditorSide bool
	Remove     bool
}

// Conflict is one occupied chord with >=2 conflicting parties.
type Conflict struct {
	Chord   string
	Kind    ConflictKind
	Parties []ConflictParty
}

// HasUnsupportedConstraints reports whether e uses deferred when/args clauses.
func HasUnsupportedConstraints(e FileEntry) bool {
	return strings.TrimSpace(e.When) != "" || (len(e.Args) > 0 && string(e.Args) != "null")
}

// ParseEntryCommand splits a command string into its canonical ID and whether
// it is a "-command" unbind row.
func ParseEntryCommand(raw string) (id string, remove bool) {
	id = strings.TrimSpace(raw)
	remove = strings.HasPrefix(id, "-")
	id = strings.TrimSpace(strings.TrimPrefix(id, "-"))
	return id, remove
}

// SplitKeyTokens splits one VS Code key segment (e.g. "ctrl+shift+p") into
// lowercased modifier tokens and the trailing key token.
func SplitKeyTokens(s string) (mods []string, key string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, " ") {
		return nil, "", false
	}
	parts := strings.Split(strings.ToLower(s), "+")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return nil, "", false
	}
	return parts[:len(parts)-1], parts[len(parts)-1], true
}

// ClassifyConflict determines whether parties on the same chord constitute
// a reportable conflict and its tier.
func ClassifyConflict(parties []ConflictParty) (ConflictKind, bool) {
	appIDs := map[string]bool{}
	allEsc := true
	hasEditor := false
	for _, p := range parties {
		if p.EditorSide {
			hasEditor = true
			continue
		}
		appIDs[p.ID] = true
		if p.Source != SourceEsc {
			allEsc = false
		}
	}
	switch {
	case len(appIDs) >= 2 && !allEsc:
		return ConflictTrue, true
	case len(appIDs) == 1 && hasEditor:
		return ConflictEditorPriority, true
	default:
		return 0, false
	}
}

// ReadRaws reads path as raw JSON array elements; missing file yields (nil, nil).
func ReadRaws(path string) ([]json.RawMessage, error) {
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

// FormatRaws formats raw JSON elements as a tab-indented JSON array preserving
// each element verbatim.
func FormatRaws(rows []json.RawMessage) []byte {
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
	return []byte(sb.String())
}

// WriteRaws writes rows as a format-preserving JSON array, creating parent dirs.
// It writes a same-directory temp file and renames it into place so a crash
// never leaves a torn keybindings.json.
func WriteRaws(path string, rows []json.RawMessage) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, ".keybindings-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(FormatRaws(rows)); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	var renameErr error
	for attempt := 0; attempt < 8; attempt++ {
		if renameErr = os.Rename(tmpName, path); renameErr == nil {
			return nil
		}
		if !os.IsPermission(renameErr) && !strings.Contains(strings.ToLower(renameErr.Error()), "being used by another process") {
			break
		}
		time.Sleep(time.Duration(5+attempt*5) * time.Millisecond)
	}
	return renameErr
}

// NewRowRaw marshals a single key/command entry into raw JSON.
func NewRowRaw(key, command string) (json.RawMessage, error) {
	return json.Marshal(FileEntry{Key: key, Command: command})
}
