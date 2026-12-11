package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// Doc.LanguageID: override wins, clearing falls back to the
// extension-derived ID.
func TestDocLanguageIDOverride(t *testing.T) {
	d := &buffers.Doc{Rel: "notes.txt"}
	if got := d.LanguageID(); got != "" {
		t.Fatalf("auto .txt LanguageID = %q, want empty", got)
	}
	d.SetLangOverride("go")
	if got := d.LanguageID(); got != "go" {
		t.Fatalf("override LanguageID = %q, want go", got)
	}
	d.SetLangOverride("")
	if got := d.LanguageID(); got != "" {
		t.Fatalf("cleared LanguageID = %q, want empty (extension-derived)", got)
	}
	g := &buffers.Doc{Rel: "main.go"}
	if got := g.LanguageID(); got != "go" {
		t.Fatalf(".go LanguageID = %q, want go", got)
	}
}

// The picker list is the LSP registry's languageIDs (plus Plain
// Text), Auto Detect first; search text carries ID + extensions.
func TestLanguagePickItemsRegistry(t *testing.T) {
	a := New()
	a.langTargetRel = "src/top.go"
	items := a.languagePickItems()
	if len(items) < 8 {
		t.Fatalf("items = %d, want registry languages + auto + plaintext", len(items))
	}
	if items[0].Title != "Auto Detect" || items[0].LangID != "" || items[0].LangRel != "src/top.go" {
		t.Fatalf("first item = %+v, want Auto Detect for src/top.go", items[0])
	}
	byID := map[string]pickItem{}
	for _, it := range items {
		byID[it.LangID] = it
	}
	for _, id := range []string{"go", "python", "typescript", "javascript", "c", "cpp", "csharp", "java", "plaintext"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("no picker item for languageID %q (have %v)", id, keysOf(byID))
		}
	}
	if py := byID["python"]; !strings.Contains(py.Search, ".py") || !strings.Contains(py.Search, "python") {
		t.Errorf("python item search = %q, want id + .py", py.Search)
	}
	// Registry surface the picker is built from.
	found := false
	for _, li := range lsp.AllLanguages() {
		if li.ID == "go" && len(li.Extensions) > 0 && li.Extensions[0] == ".go" {
			found = true
		}
	}
	if !found {
		t.Error("lsp.AllLanguages lacks go/.go")
	}
}

func keysOf(m map[string]pickItem) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// File-tree right-click → "Language: Auto (Go)" → picker → Python:
// the override is recorded before the file ever opens, and opening
// it applies both the LSP languageID and the Python syntax.
// Re-picking Auto Detect clears back to extension derivation, and
// changing an already-open doc switches syntax in place.
func TestLanguageOverrideViaContextMenu(t *testing.T) {
	a, tt := openTreeApp(t)
	rel := "src/top.go"

	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if err := tt.RightClick("top.go"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(50 * time.Millisecond)
	label := a.languageMenuLabel(rel)
	if label != "Language: Auto (Go)" {
		t.Fatalf("menu label = %q, want Language: Auto (Go)", label)
	}
	found := false
	for _, m := range tt.Menu() {
		if m == label {
			found = true
		}
	}
	if !found {
		t.Fatalf("file context menu = %v, want %q", tt.Menu(), label)
	}
	if err := tt.ChooseMenuItem(label); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.pickerMode.Peek(); got != "language" {
		t.Fatalf("pickerMode = %q, want language", got)
	}
	// Pick Python through the real choose path.
	var py pickItem
	for _, it := range a.languagePickItems() {
		if it.LangID == "python" {
			py = it
		}
	}
	if py.LangID == "" {
		t.Fatal("no python pick item")
	}
	a.choosePick(py)
	if got := a.langOverrides[rel]; got != "python" {
		t.Fatalf("langOverrides[%q] = %q, want python", rel, got)
	}
	if a.pickerOpen.Peek() {
		t.Error("picker still open after choosing")
	}

	// Opening applies override to LanguageID and buffer syntax.
	d := a.openRel(rel, nil, false)
	if d == nil {
		t.Fatal("openRel = nil")
	}
	if got := d.LanguageID(); got != "python" {
		t.Fatalf("LanguageID after open = %q, want python", got)
	}
	if lang := d.Buffer.Language(); lang == nil || lang.Name != "Python" {
		t.Fatalf("buffer syntax = %v, want Python (syntax follows override)", lang)
	}
	if got := a.languageMenuLabel(rel); got != "Language: Python" {
		t.Fatalf("menu label with override = %q, want Language: Python", got)
	}

	// Changing the open doc switches language + syntax in place.
	a.setLanguageOverride(rel, "go")
	if got := d.LanguageID(); got != "go" {
		t.Fatalf("LanguageID after switch = %q, want go", got)
	}
	if lang := d.Buffer.Language(); lang == nil || lang.Name != "Go" {
		t.Fatalf("buffer syntax after switch = %v, want Go", lang)
	}

	// Auto Detect clears: back to extension derivation for both.
	a.setLanguageOverride(rel, "")
	if _, ok := a.langOverrides[rel]; ok {
		t.Fatalf("override not cleared: %v", a.langOverrides)
	}
	if got := d.LanguageID(); got != "go" {
		t.Fatalf("LanguageID after clear = %q, want go (from .go)", got)
	}
	if lang := d.Buffer.Language(); lang == nil || lang.Name != "Go" {
		t.Fatalf("buffer syntax after clear = %v, want Go (LanguageFor)", lang)
	}
}

// Session persistence: the override written by saveSessionSoon
// round-trips through the settings JSON, and restoreSession
// repopulates the bundle map and applies it to reopened docs.
func TestLanguageOverrideSessionRoundTrip(t *testing.T) {
	a, tt := openTreeApp(t)
	rel := "src/top.go"
	d := a.openRel(rel, nil, false)
	if d == nil {
		t.Fatal("openRel = nil")
	}
	a.setLanguageOverride(rel, "python")
	a.saveSessionSoon()

	ses := a.settings.Sessions[a.projectKey]
	if ses.Languages[rel] != "python" {
		t.Fatalf("session Languages = %v, want python on %q", ses.Languages, rel)
	}
	raw, err := json.Marshal(a.settings)
	if err != nil {
		t.Fatal(err)
	}
	var back Settings
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if got := back.Sessions[a.projectKey].Languages[rel]; got != "python" {
		t.Fatalf("JSON round-trip Languages = %q, want python", got)
	}

	// Simulate a cold reopen: forget in-memory state, restore.
	a.langOverrides = nil
	d.SetLangOverride("")
	d.Buffer.SetLanguage(editor.LanguageFor(rel))
	a.restoreSession()
	tt.Advance(100 * time.Millisecond)
	if got := a.langOverrides[rel]; got != "python" {
		t.Fatalf("restored map = %q, want python", got)
	}
	if got := d.LanguageID(); got != "python" {
		t.Fatalf("restored doc LanguageID = %q, want python", got)
	}
}
