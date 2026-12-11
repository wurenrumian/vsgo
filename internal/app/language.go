package app

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
)

// Per-file language override (T-0037 余项): a Doc's LSP languageID
// (and, where the framework has a syntax for it, its highlighting)
// can be re-decided by the user — for no-suffix scripts or a .txt
// holding Go. The override lives in the bundle mirror
// (App.langOverrides, rel -> languageID), is copied onto
// Doc.LangOverride when a doc is opened, and persists in the
// session's Languages. "" is never stored: absence means auto.

// syntaxLanguageForID maps an LSP languageID to the framework's
// syntax language for highlighting: LanguageNamed first (it knows
// the aliases: csharp -> C#, cpp -> C++, ...), then by the ID's
// first registered extension (typescriptreact -> .tsx -> TypeScript).
// "plaintext" and unmapped IDs get nil (plain text).
func syntaxLanguageForID(id string) *editor.Language {
	if id == "" || id == "plaintext" {
		return nil
	}
	if l := editor.LanguageNamed(id); l != nil {
		return l
	}
	for _, li := range lsp.AllLanguages() {
		if li.ID == id && len(li.Extensions) > 0 {
			return editor.LanguageNamed(strings.TrimPrefix(li.Extensions[0], "."))
		}
	}
	return nil
}

// languageDisplayName is the human label for a languageID: the
// syntax language's Name when known, else the ID itself.
func languageDisplayName(id string) string {
	if id == "" || id == "plaintext" {
		return "Plain Text"
	}
	if l := syntaxLanguageForID(id); l != nil {
		return l.Name
	}
	return id
}

// applyStoredLanguage copies the bundle override for d.Rel onto d
// (and its buffer's syntax) when a stored one exists. Called right
// after bufs.Open, before wireEditor/Track, so the first didOpen
// already carries the override languageId.
func (a *App) applyStoredLanguage(d *buffers.Doc) {
	if d == nil {
		return
	}
	if ov := a.langOverrides[d.Rel]; ov != "" {
		d.SetLangOverride(ov)
		if d.Buffer != nil {
			d.Buffer.SetLanguage(syntaxLanguageForID(ov))
		}
	}
}

// setLanguageOverride records (id != "") or clears (id == "") the
// override for rel, persists the session, and — for an open doc —
// switches its syntax and rewires LSP through the same
// untrack/track sequence closeDocNow/openRel use (didClose for the
// old language, didOpen with the new languageId from the sync loop).
func (a *App) setLanguageOverride(rel, id string) {
	if rel == "" {
		return
	}
	if id == "" {
		delete(a.langOverrides, rel)
	} else {
		if a.langOverrides == nil {
			a.langOverrides = map[string]string{}
		}
		a.langOverrides[rel] = id
	}
	if a.bufs != nil {
		if d, ok := a.bufs.Get(rel); ok && !d.IsImage {
			d.SetLangOverride(id)
			if d.Buffer != nil {
				if id == "" {
					d.Buffer.SetLanguage(editor.LanguageFor(rel))
				} else {
					d.Buffer.SetLanguage(syntaxLanguageForID(id))
				}
			}
			if a.lspm != nil {
				a.lspm.Untrack(d.URI())
				a.lspm.Track(d)
			}
			a.evictDocSymbols(rel)
			a.fetchDocSymbols(d)
		}
	}
	a.saveSessionSoon()
}

// languageMenuLabel is the file context menu's language item text:
// the picked mode, or the auto-detected one it would fall back to.
func (a *App) languageMenuLabel(rel string) string {
	if ov := a.langOverrides[rel]; ov != "" {
		return "Language: " + languageDisplayName(ov)
	}
	auto := lsp.LanguageIDForPath(rel)
	if auto == "" {
		return "Language: Auto (Plain Text)"
	}
	return "Language: Auto (" + languageDisplayName(auto) + ")"
}

// languagePickItems is the "language" picker mode's rows: Auto
// Detect first (clears the override), then one row per languageID
// the LSP registry serves, then Plain Text. Search covers each
// row's ID and extensions.
func (a *App) languagePickItems() []pickItem {
	rel := a.langTargetRel
	items := []pickItem{{
		ID:      "lang:auto",
		Title:   "Auto Detect",
		Sub:     a.languageMenuLabel(rel),
		LangRel: rel,
		LangID:  "",
	}}
	for _, li := range lsp.AllLanguages() {
		items = append(items, pickItem{
			ID:      "lang:" + li.ID,
			Title:   languageDisplayName(li.ID),
			Sub:     li.ID,
			Search:  li.ID + " " + strings.Join(li.Extensions, " "),
			LangRel: rel,
			LangID:  li.ID,
		})
	}
	items = append(items, pickItem{
		ID:      "lang:plaintext",
		Title:   "Plain Text",
		Sub:     "plaintext",
		Search:  "plaintext txt text",
		LangRel: rel,
		LangID:  "plaintext",
	})
	return items
}

// openLanguagePicker opens the picker in "language" mode for rel
// (file tree context menu; the line-mode picker is the template).
// Esc cancels without touching any state: items only act on Enter.
func (a *App) openLanguagePicker(rel string) {
	if rel == "" {
		return
	}
	a.langTargetRel = rel
	a.pickerMode.Set("language")
	a.pickerQuery.Set("")
	a.pickerOpen.Set(true)
	a.resetPickerSelection()
	a.focusPickerInput()
}
