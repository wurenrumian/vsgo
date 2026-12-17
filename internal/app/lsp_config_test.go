package app

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

func TestDestroyBundleDropsLSPBundleSnapshot(t *testing.T) {
	a, _ := openTreeApp(t)
	b := a.activeBundle
	if b == nil {
		t.Fatal("no active bundle")
	}
	a.refreshLSPBundleSnapshot(b)
	a.settingsUserRawMu.Lock()
	_, ok := a.lspBundleSnaps[b]
	a.settingsUserRawMu.Unlock()
	if !ok {
		t.Fatal("snapshot not created")
	}
	a.activeBundle = nil // destroyBundleMode refuses the active bundle
	if !a.destroyBundle(b) {
		t.Fatal("destroyBundle returned false")
	}
	a.settingsUserRawMu.Lock()
	_, still := a.lspBundleSnaps[b]
	a.settingsUserRawMu.Unlock()
	if still {
		t.Fatal("lspBundleSnaps kept a destroyed bundle")
	}
}

// T-0036: workspace/configuration answers come from the merged
// effective settings (user + folder .vsgo/settings.json): a custom
// folder section object is returned for its section; an unknown
// section returns {}; the empty section returns the full object.
func TestConfigurationFromFolderSettings(t *testing.T) {
	_ = tempSettingsFile(t)
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{"mySection":{"alpha":1},"editorTabSize":3}`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if a.lspm == nil || a.lspm.ConfigurationFunc == nil {
		t.Fatal("bundle manager has no ConfigurationFunc")
	}
	got := a.lspm.ConfigurationFunc("mySection")
	obj, ok := got.(map[string]any)
	if !ok || obj["alpha"] != float64(1) {
		t.Fatalf("mySection = %#v, want map[alpha:1] from folder settings", got)
	}
	if miss := a.lspm.ConfigurationFunc("noSuchSection"); miss == nil {
		t.Fatal("unknown section returned nil, want {}")
	} else if obj, ok := miss.(map[string]any); !ok || len(obj) != 0 {
		t.Fatalf("unknown section = %#v, want {}", miss)
	}
	full := a.lspm.ConfigurationFunc("")
	fullObj, ok := full.(map[string]any)
	if !ok {
		t.Fatalf("empty section = %#v, want the full merged object", full)
	}
	if _, ok := fullObj["mySection"]; !ok {
		t.Fatalf("full object missing mySection: keys present=%v", len(fullObj))
	}
	// Folder-whitelisted keys ride the effective rules: the folder
	// set editorTabSize 3, so the merged object carries 3.
	if fullObj["editorTabSize"] != 3 {
		t.Fatalf("full[editorTabSize] = %#v, want 3 (folder override)", fullObj["editorTabSize"])
	}
}

func TestConfigurationUserExtraAndDottedSections(t *testing.T) {
	p := tempSettingsFile(t)
	userJSON := `{"themeMode":"dark","gopls":{"staticcheck":true,"ui":{"completion":{"usePlaceholders":true}}},"python.analysis":{"typeCheckingMode":"basic"}}`
	if err := os.WriteFile(p, []byte(userJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := writeTreeFixture(t)
	writeFolderSettings(t, dir, `{"gopls":{"staticcheck":false,"analyses":{"unusedparams":true}}}`)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	// User-level dotted section + nested drill-down + scalar return.
	if got := a.lspm.ConfigurationFunc("python.analysis.typeCheckingMode"); got != "basic" {
		t.Fatalf("python.analysis.typeCheckingMode = %#v, want basic", got)
	}
	if got := a.lspm.ConfigurationFunc("gopls.ui.completion.usePlaceholders"); got != true {
		t.Fatalf("gopls.ui.completion.usePlaceholders = %#v, want true", got)
	}
	// Trusted folder overrides leaf key while preserving sibling user keys.
	if got := a.lspm.ConfigurationFunc("gopls.staticcheck"); got != false {
		t.Fatalf("gopls.staticcheck = %#v, want false (folder override)", got)
	}
	if got := a.lspm.ConfigurationFunc("gopls.analyses.unusedparams"); got != true {
		t.Fatalf("gopls.analyses.unusedparams = %#v, want true (folder)", got)
	}
}

func TestApplyCompletionAdditionalEdits(t *testing.T) {
	_ = tempSettingsFile(t)
	dir := writeTreeFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel failed")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: d.Buffer.Len(), Text: "package main\n\nfunc main() {\n\tfmt.Println()\n}\n"})
	st := a.focusedEditorStateFor(d)
	curBefore := len("package main\n\nfunc main() {\n\tfmt.Println")
	st.Select(curBefore, curBefore)

	imp := "import \"fmt\"\n"
	a.applyCompletionAdditionalEdits(d, st, []lsp.Edit{{
		URI:       d.URI(),
		StartLine: 1, StartChar: 0,
		EndLine: 1, EndChar: 0,
		NewText:  imp,
		Encoding: "utf-8",
	}}, 3, 0)

	got := d.Snapshot().String()
	want := "package main\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println()\n}\n"
	if got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if st.Cursor() != curBefore+len(imp) {
		t.Fatalf("cursor = %d, want %d", st.Cursor(), curBefore+len(imp))
	}
}
