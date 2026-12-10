package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func hasPanelText(texts []string, want string) bool {
	for _, s := range texts {
		if s == want {
			return true
		}
	}
	return false
}

// TestSSHImportedHostsPanel: opening the panel lists the
// ~/.ssh/config aliases (via the sshConfigPath seam); clicking a row
// adopts the entry's resolved values wholesale — stale fields clear,
// sshRoot/sshPass stay untouched, and no connection starts.
func TestSSHImportedHostsPanel(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config")
	content := "Host webprod\n" +
		"    HostName example.com\n" +
		"    User alice\n" +
		"    Port 2222\n" +
		"    IdentityFile ~/.ssh/webkey\n" +
		"\n" +
		"Host plainhost\n" +
		"    HostName plain.example.com\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	a := newPanelTestApp(t)
	a.sshConfigPath = cfgPath
	// Stale field values a click must overwrite (or clear); root and
	// password must survive every click untouched.
	a.sshUser.Set("staleuser")
	a.sshPort.Set("9999")
	a.sshKey.Set("stale-key")
	a.sshRoot.Set("staleremote")
	a.sshPass.Set("secretpw")

	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(150 * time.Millisecond)
	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)

	texts := tt.Texts()
	for _, want := range []string{"OpenSSH config", "webprod — alice@example.com:2222", "plainhost — plain.example.com"} {
		if !hasPanelText(texts, want) {
			t.Errorf("panel texts missing %q; texts=%q", want, texts)
		}
	}
	// T-0052: with config entries the panel opens in list state —
	// saved hosts plus the Custom… entry, no manual form rows.
	if !hasPanelText(texts, "Custom…") {
		t.Errorf("panel missing Custom… entry; texts=%q", texts)
	}
	if hasPanelText(texts, "Identity file") {
		t.Errorf("manual form visible in list state; texts=%q", texts)
	}

	if err := tt.Click("webprod — alice@example.com:2222"); err != nil {
		t.Fatalf("click imported row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.sshHost.Peek(); got != "webprod" {
		t.Errorf("host field = %q, want webprod", got)
	}
	if got := a.sshUser.Peek(); got != "alice" {
		t.Errorf("user field = %q, want alice", got)
	}
	if got := a.sshPort.Peek(); got != "2222" {
		t.Errorf("port field = %q, want 2222", got)
	}
	if got := a.sshKey.Peek(); got != "~/.ssh/webkey" {
		t.Errorf("identity field = %q, want ~/.ssh/webkey", got)
	}
	if got := a.sshRoot.Peek(); got != "staleremote" {
		t.Errorf("root field = %q, want untouched staleremote", got)
	}
	if got := a.sshPass.Peek(); got != "secretpw" {
		t.Errorf("password field = %q, want untouched secretpw", got)
	}
	if !a.sshOpen.Peek() {
		t.Error("panel closed after fill, want it to stay open (fill never connects)")
	}
	if got := a.serverText.Peek(); got != "" {
		t.Errorf("serverText = %q, want empty (fill must not start a connection)", got)
	}

	// Picking a row landed in the form state (pre-filled, still
	// no connection); Back returns to the list for the next pick.
	if !hasPanelText(tt.Texts(), "Identity file") || !hasPanelText(tt.Texts(), "← Back to hosts") {
		t.Errorf("row pick did not land in form state; texts=%q", tt.Texts())
	}
	if err := tt.Click("← Back to hosts"); err != nil {
		t.Fatalf("back-to-hosts click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	texts = tt.Texts()
	if hasPanelText(texts, "Identity file") {
		t.Errorf("form still visible after Back; texts=%q", texts)
	}
	if !hasPanelText(texts, "plainhost — plain.example.com") {
		t.Errorf("back in list state missing plainhost row; texts=%q", texts)
	}

	// The plain entry has no User/Port/IdentityFile: clicking it
	// clears the previously adopted values instead of leaving them.
	if err := tt.Click("plainhost — plain.example.com"); err != nil {
		t.Fatalf("click plain imported row: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if got := a.sshHost.Peek(); got != "plainhost" {
		t.Errorf("host field = %q, want plainhost", got)
	}
	if got := a.sshUser.Peek(); got != "" {
		t.Errorf("user field = %q, want cleared", got)
	}
	if got := a.sshPort.Peek(); got != "" {
		t.Errorf("port field = %q, want cleared", got)
	}
	if got := a.sshKey.Peek(); got != "" {
		t.Errorf("identity field = %q, want cleared", got)
	}
	if got := a.sshPass.Peek(); got != "secretpw" {
		t.Errorf("password field = %q, want untouched secretpw", got)
	}
}

// TestSSHPanelNoSavedHostsShowsFormDirectly: no config file at the
// seam path and no SSH recents -> no OpenSSH config section and no
// empty list page: the panel opens straight in the manual form
// (T-0052), with no Custom…/Back entries anywhere.
func TestSSHPanelNoSavedHostsShowsFormDirectly(t *testing.T) {
	a := newPanelTestApp(t) // sshConfigPath points at a nonexistent file
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(150 * time.Millisecond)
	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if hasPanelText(tt.Texts(), "OpenSSH config") {
		t.Errorf("OpenSSH config section visible without a config file; texts=%q", tt.Texts())
	}
	if entries := a.sshImportedHosts.Peek(); len(entries) != 0 {
		t.Errorf("imported hosts = %v, want empty", entries)
	}
	for _, want := range []string{"Host", "Identity file"} {
		if !hasPanelText(tt.Texts(), want) {
			t.Errorf("form label %q missing with no saved hosts; texts=%q", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"Custom…", "← Back to hosts"} {
		if hasPanelText(tt.Texts(), unwanted) {
			t.Errorf("%q visible with no saved hosts; texts=%q", unwanted, tt.Texts())
		}
	}
}

// TestSSHPanelListEscAndCustomEntry covers the list state's
// edges (T-0052): Esc closes the panel; Custom… enters the form;
// reopening resets to the list even when closed from the form.
func TestSSHPanelListEscAndCustomEntry(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfgPath, []byte("Host onlyhost\n    HostName only.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newPanelTestApp(t)
	a.sshConfigPath = cfgPath
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(150 * time.Millisecond)

	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if !hasPanelText(tt.Texts(), "Custom…") || hasPanelText(tt.Texts(), "Identity file") {
		t.Fatalf("open did not land in list state; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.sshOpen.Peek() {
		t.Errorf("panel still open after Esc in list state; texts=%q", tt.Texts())
	}

	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("Custom…"); err != nil {
		t.Fatalf("Custom… click: %v; texts=%q", err, tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if !hasPanelText(tt.Texts(), "Identity file") || !hasPanelText(tt.Texts(), "Host") {
		t.Fatalf("Custom… did not enter the form; texts=%q", tt.Texts())
	}
	if got := a.serverText.Peek(); got != "" {
		t.Errorf("serverText = %q, want empty (Custom… must not dial)", got)
	}

	// Closed from the form, reopened: back to list state.
	a.sshOpen.Set(false)
	tt.Advance(100 * time.Millisecond)
	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if hasPanelText(tt.Texts(), "Identity file") || !hasPanelText(tt.Texts(), "Custom…") {
		t.Errorf("reopen did not reset to list state; texts=%q", tt.Texts())
	}
}

// TestSSHImportedHostsRefreshOnReopen: editing the config while the
// panel is closed shows up the next time it opens (the sshOpen watch
// re-reads the file on every open).
func TestSSHImportedHostsRefreshOnReopen(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfgPath, []byte("Host firsthost\n    HostName first.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newPanelTestApp(t)
	a.sshConfigPath = cfgPath
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(150 * time.Millisecond)

	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if !hasPanelText(tt.Texts(), "firsthost — first.example.com") {
		t.Fatalf("first open missing firsthost; texts=%q", tt.Texts())
	}

	a.sshOpen.Set(false)
	tt.Advance(150 * time.Millisecond)
	if err := os.WriteFile(cfgPath, []byte("Host secondhost\n    HostName second.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a.sshOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	texts := tt.Texts()
	if !hasPanelText(texts, "secondhost — second.example.com") {
		t.Errorf("reopen missing secondhost; texts=%q", texts)
	}
	if hasPanelText(texts, "firsthost — first.example.com") {
		t.Errorf("reopen still shows stale firsthost; texts=%q", texts)
	}
}
