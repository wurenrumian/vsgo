package app

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func recordLocaleSeam(t *testing.T) *[]string {
	t.Helper()
	var tags []string
	restore := setAppLocale
	setAppLocale = func(tag string) { tags = append(tags, tag) }
	t.Cleanup(func() { setAppLocale = restore })
	return &tags
}

func TestLocaleSchemaField(t *testing.T) {
	f, ok := fieldOf("locale")
	if !ok {
		t.Fatal("locale missing from schema")
	}
	if f.Kind != settingsKindEnum || f.Folder {
		t.Errorf("locale kind/folder = %q/%v, want enum/false", f.Kind, f.Folder)
	}
	if !slices.Equal(f.Options, []string{"", "en", "zh-Hans"}) {
		t.Errorf("locale options = %q, want [\"\" en zh-Hans]", f.Options)
	}
	if f.Category != settingsCategoryAppearance {
		t.Errorf("locale category = %q, want %q", f.Category, settingsCategoryAppearance)
	}
	if !slices.Contains(prefsKeys(), "locale") {
		t.Errorf("prefsKeys missing locale: %v", prefsKeys())
	}
	if got := settingsRowTitle("locale"); got != "Locale" {
		t.Errorf("locale title = %q, want Locale", got)
	}
}

func TestApplyLocaleSeam(t *testing.T) {
	tags := recordLocaleSeam(t)
	a := New()
	closeAppOnCleanup(t, a)
	for _, tc := range []struct{ in, want string }{
		{"zh-Hans", "zh-Hans"},
		{"en", "en"},
		{"", ""},
		{"fr", ""},
		{"ZH-hans", ""},
	} {
		a.settings.Locale = tc.in
		a.applyLocale()
	}
	want := []string{"zh-Hans", "en", "", "", ""}
	if !slices.Equal(*tags, want) {
		t.Fatalf("seam tags = %q, want %q", *tags, want)
	}
}

func TestSetUserPrefLocalePersists(t *testing.T) {
	tags := recordLocaleSeam(t)
	a, tt, p := openSettingsApp(t)
	if err := a.setUserPref("locale", json.RawMessage(`"zh-Hans"`)); err != nil {
		t.Fatal(err)
	}
	if got := a.settings.Locale; got != "zh-Hans" {
		t.Fatalf("settings.Locale = %q, want zh-Hans", got)
	}
	if !slices.Contains(*tags, "zh-Hans") {
		t.Fatalf("seam tags = %q, want zh-Hans", *tags)
	}
	if !pollUntil(tt, func() bool { return loadSettings(p).Locale == "zh-Hans" }) {
		t.Fatalf("persisted locale = %q, want zh-Hans", loadSettings(p).Locale)
	}
	if err := a.setUserPref("locale", json.RawMessage(`"bogus"`)); err != nil {
		t.Fatal(err)
	}
	if got := a.settings.Locale; got != "" {
		t.Fatalf("unknown locale normalized to %q, want \"\"", got)
	}
}

func TestLocalePanelRowVisible(t *testing.T) {
	_ = recordLocaleSeam(t)
	_, tt, _ := openSettingsApp(t)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("Locale") || !tt.HasText("Interface language.") {
		t.Fatalf("Locale row missing from Appearance panel; texts=%q", tt.Texts())
	}
}
