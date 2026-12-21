package app

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
)

// (and, where the framework has a syntax for it, its highlighting)

// syntaxLanguageForID maps an LSP languageID to the framework's
func syntaxLanguageForID(id string) *editor.Language {
	if id == "" || id == "plaintext" {
		return nil
	}
	// The React language IDs carry JSX support the framework's plain
	// JavaScript/TypeScript definitions do not.
	switch id {
	case "javascriptreact":
		return buffers.SyntaxLanguageFor("x.jsx")
	case "typescriptreact":
		return buffers.SyntaxLanguageFor("x.tsx")
	case "shellscript":
		return editor.LanguageNamed("bash")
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
		return locales.LanguagePlainText()
	}
	if l := syntaxLanguageForID(id); l != nil {
		return l.Name
	}
	return id
}

// applyStoredLanguage copies the bundle override for d.Rel onto d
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

// setLanguageOverride sets or clears the language override for rel.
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
					d.Buffer.SetLanguage(buffers.SyntaxLanguageFor(rel))
				} else {
					d.Buffer.SetLanguage(syntaxLanguageForID(id))
				}
			}
			if a.lspm != nil && !d.Untitled() {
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
func (a *App) languagePickItems() []pickItem {
	rel := a.langTargetRel
	items := []pickItem{{
		ID:      "lang:auto",
		Title:   locales.LanguageAutoDetect(),
		Sub:     a.languageMenuLabel(rel),
		LangRel: rel,
		LangID:  "",
	}}
	seen := map[string]bool{}
	for _, li := range lsp.AllLanguages() {
		seen[li.ID] = true
		items = append(items, pickItem{
			ID:      "lang:" + li.ID,
			Title:   languageDisplayName(li.ID),
			Sub:     li.ID,
			Search:  li.ID + " " + strings.Join(li.Extensions, " "),
			LangRel: rel,
			LangID:  li.ID,
		})
	}
	for _, extra := range []struct {
		id     string
		search string
	}{
		{"json", "json"},
		{"yaml", "yaml yml"},
		{"toml", "toml"},
		{"markdown", "markdown md"},
		{"shellscript", "shell bash sh zsh"},
		{"sql", "sql"},
		{"rust", "rust rs"},
		{"html", "html htm"},
		{"css", "css scss"},
		{"xml", "xml svg"},
		{"dockerfile", "dockerfile docker"},
		{"diff", "diff patch"},
	} {
		if seen[extra.id] || syntaxLanguageForID(extra.id) == nil {
			continue
		}
		items = append(items, pickItem{
			ID:      "lang:" + extra.id,
			Title:   languageDisplayName(extra.id),
			Sub:     extra.id,
			Search:  extra.search,
			LangRel: rel,
			LangID:  extra.id,
		})
	}
	items = append(items, pickItem{
		ID:      "lang:plaintext",
		Title:   locales.LanguagePlainText(),
		Sub:     "plaintext",
		Search:  "plaintext txt text",
		LangRel: rel,
		LangID:  "plaintext",
	})
	return items
}

// openLanguagePicker opens the picker in "language" mode for rel
func (a *App) openLanguagePicker(rel string) {
	if rel == "" {
		return
	}
	if a.pickerShowsMode("language") {
		a.closePicker()
		return
	}
	a.langTargetRel = rel
	a.pickerMode.Set("language")
	a.pickerQuery.Set("")
	a.showPicker()
	a.resetPickerSelection()
	a.focusPickerInput()
}
