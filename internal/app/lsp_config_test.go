package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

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
