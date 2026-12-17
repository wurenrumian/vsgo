package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// Policy A matrix (T-0065): marked always wins; explicit local
// trusts; restore and explicit remote restrict.
func TestResolveTrustMatrix(t *testing.T) {
	cases := []struct {
		intent trustIntent
		marked bool
		want   bool
	}{
		{trustIntentExplicitLocal, false, true},
		{trustIntentExplicitLocal, true, true},
		{trustIntentExplicitRemote, false, false},
		{trustIntentExplicitRemote, true, true},
		{trustIntentRestore, false, false},
		{trustIntentRestore, true, true},
	}
	for _, c := range cases {
		if got := resolveTrust(c.intent, c.marked); got != c.want {
			t.Errorf("resolveTrust(%d, %v) = %v, want %v", c.intent, c.marked, got, c.want)
		}
	}
	if got := intentForTransport(&transport.SSH{}); got != trustIntentExplicitRemote {
		t.Errorf("intentForTransport(SSH) = %d, want explicitRemote", got)
	}
	if got := intentForTransport(&transport.Local{}); got != trustIntentExplicitLocal {
		t.Errorf("intentForTransport(Local) = %d, want explicitLocal", got)
	}
}

// trustFixtureApp opens a git fixture (with a folder tabSize of 7
// overriding the user 3) under the given intent and returns the app.
func trustFixtureApp(t *testing.T, intent trustIntent) (*App, *ui.Tester) {
	t.Helper()
	enableTestLSP(t)
	tempSettingsFile(t)
	dir := writeGitFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, ".vsgo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".vsgo", "settings.json"),
		[]byte(`{"editorTabSize":7}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.settings.EditorTabSize = 3
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	a.openProjectIntent(lt, intent)
	tt.Advance(200 * time.Millisecond)
	return a, tt
}
func stagedState(t *testing.T, a *App, rel string) byte {
	t.Helper()
	return a.git.Refresh(context.Background()).Files[rel].Staged
}

// Explicit local open: trusted immediately, mark persisted, folder
// settings applied, LSP gate open.
func TestExplicitLocalOpenTrusted(t *testing.T) {
	a, _ := trustFixtureApp(t, trustIntentExplicitLocal)
	if a.activeBundle == nil || !a.activeBundle.trusted {
		t.Fatalf("explicit local bundle not trusted: %+v", a.activeBundle)
	}
	if !a.isProjectMarked(a.activeBundle.key) {
		t.Errorf("explicit local open did not persist the trust mark (keys=%v)", a.trustedProjectKeys())
	}
	if got := a.effectiveTabSize(); got != 7 {
		t.Errorf("effectiveTabSize = %d, want folder 7", got)
	}
	if a.lspm.Disabled() {
		t.Errorf("LSP gate disabled on trusted project")
	}
}

// Restore open (batch31 default change): restricted — folder layer
// skipped, LSP gate closed, git stage blocked with no git write;
// then the Trust action flips all three gates and persists.
func TestRestoreRestrictedThenTrustChain(t *testing.T) {
	a, tt := trustFixtureApp(t, trustIntentRestore)
	b := a.activeBundle
	if b == nil || b.trusted {
		t.Fatalf("restore bundle trusted=%v, want restricted", b != nil && b.trusted)
	}
	if got := a.effectiveTabSize(); got != 3 {
		t.Errorf("restricted effectiveTabSize = %d, want user 3 (folder layer skipped)", got)
	}
	if !a.lspm.Disabled() {
		t.Errorf("LSP gate open on restricted project")
	}
	a.gitStageRel("untracked.go", true)
	if got := stagedState(t, a, "untracked.go"); got == 'A' {
		t.Fatalf("git stage ran on restricted project (Staged=%c)", got)
	}

	// Trust: mark + folder + LSP + git all unlock.
	a.trustActiveProject()
	if !b.trusted {
		t.Fatalf("bundle still restricted after trustActiveProject")
	}
	if !a.isProjectMarked(b.key) {
		t.Errorf("trust mark not recorded (keys=%v)", a.trustedProjectKeys())
	}
	if got := a.effectiveTabSize(); got != 7 {
		t.Errorf("after trust effectiveTabSize = %d, want folder 7", got)
	}
	if a.lspm.Disabled() {
		t.Errorf("LSP gate still disabled after trust")
	}
	a.gitStageRel("untracked.go", true)
	if !pollUntil(tt, func() bool { return stagedState(t, a, "untracked.go") == 'A' }) {
		t.Fatalf("git stage still blocked after trust (Staged=%c)", stagedState(t, a, "untracked.go"))
	}

	// Restrict: mark deleted, gates close again immediately.
	a.restrictActiveProject()
	if b.trusted {
		t.Fatalf("bundle still trusted after restrictActiveProject")
	}
	if a.isProjectMarked(b.key) {
		t.Errorf("trust mark survived restrict (keys=%v)", a.trustedProjectKeys())
	}
	if got := a.effectiveTabSize(); got != 3 {
		t.Errorf("after restrict effectiveTabSize = %d, want user 3", got)
	}
	if !a.lspm.Disabled() {
		t.Errorf("LSP gate open after restrict")
	}
}

// A persisted mark survives a restart: a restore-classified open of
// a previously trusted project comes up trusted without asking.
func TestMarkedProjectRestoreStaysTrusted(t *testing.T) {
	settingsPath := tempSettingsFile(t)
	dir := writeGitFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	a.openProjectIntent(lt, trustIntentExplicitLocal)
	key := a.activeBundle.key
	a.saveSettings()
	if got := loadSettings(settingsPath); !got.TrustedProjects[key] {
		t.Fatalf("mark not persisted to state file (keys=%v)", got.TrustedProjects)
	}
	a.destroyAllBundles()

	lt2, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a2 := New()
	closeAppOnCleanup(t, a2)
	tt2 := ui.NewTester(a2.View, 1200, 800)
	tt2.Advance(200 * time.Millisecond)
	a2.openProjectIntent(lt2, trustIntentRestore)
	if !a2.activeBundle.trusted {
		t.Errorf("marked project restored restricted; want trusted (key=%q)", key)
	}
}

// The trust/restrict commands are registered (palette + keybindings).
func TestTrustCommandsRegistered(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	for _, id := range []string{"workbench.action.trustProject", "workbench.action.restrictProject"} {
		if _, ok := a.commandByID(id); !ok {
			t.Errorf("command %q not registered", id)
		}
	}
}

// Fix 7: an untrusted project with formatOnSave on must save
// plainly and immediately — the LSP save chain would stall on
// WaitSynced (no servers run) until the 5s step timeout and toast
// a failure on every Ctrl+S. Also: saveDocPlain is nil-lspm safe.
func TestUntrustedSaveSkipsLSPChainAndNilLSPMSafe(t *testing.T) {
	a, tt := trustFixtureApp(t, trustIntentRestore)
	if a.activeBundle == nil || a.activeBundle.trusted {
		t.Fatalf("precondition: bundle trusted=%v, want restricted", a.activeBundle != nil && a.activeBundle.trusted)
	}
	tru := true
	a.settings.FormatOnSave = &tru
	a.settings.OrganizeImportsOnSave = &tru

	d := a.openRel("main.go", nil, false)
	if d == nil {
		t.Fatal("main.go did not open")
	}
	d.Buffer.Set("package main // edited\n")
	if !d.Buffer.Modified() {
		t.Fatal("buffer not modified")
	}
	start := time.Now()
	if !a.saveDocMode(d, false) {
		t.Fatal("saveDocMode = false on untrusted project")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("untrusted save took %v, want immediate plain save (LSP chain would stall ~5s)", elapsed)
	}
	if d.Buffer.Modified() {
		t.Fatal("untrusted save did not write the buffer (still modified)")
	}
	tt.Advance(100 * time.Millisecond)
	if a.saveChainInFlight[d] {
		t.Fatal("untrusted save entered the async LSP chain (in-flight marker set)")
	}
	content, err := os.ReadFile(filepath.Join(a.proj.T.RootAbs(), "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "// edited") {
		t.Fatalf("saved content = %q, want the edit on disk", content)
	}

	// Nil LSP manager: plain save must not panic on DidSave.
	savedMgr := a.lspm
	a.lspm = nil
	d.Buffer.Set("package main // again\n")
	if !a.saveDocPlain(d) {
		t.Fatal("saveDocPlain with nil lspm = false")
	}
	if d.Buffer.Modified() {
		t.Fatal("nil-lspm save did not write")
	}
	a.lspm = savedMgr
}

func TestFolderServerOverridesRequireTrust(t *testing.T) {
	tempSettingsFile(t)
	dir := writeGitFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, ".vsgo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".vsgo", "settings.json"),
		[]byte(`{"serverOverrides":{"clangd":"/usr/lib/llvm-20/bin/clangd"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	a.settings.ServerOverrides = map[string]string{"clangd": "/usr/bin/clangd", "gopls": "/usr/bin/gopls"}
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)

	a.openProjectIntent(lt, trustIntentRestore)
	if got := a.lspm.CommandOverride["clangd"]; got != "/usr/bin/clangd" {
		t.Fatalf("restricted clangd override = %q, want global /usr/bin/clangd", got)
	}

	a.trustActiveProject()
	if got := a.lspm.CommandOverride["clangd"]; got != "/usr/lib/llvm-20/bin/clangd" {
		t.Fatalf("trusted clangd override = %q, want folder /usr/lib/llvm-20/bin/clangd", got)
	}
	if got := a.lspm.CommandOverride["gopls"]; got != "/usr/bin/gopls" {
		t.Fatalf("trusted gopls override = %q, want preserved global /usr/bin/gopls", got)
	}

	a.restrictActiveProject()
	if got := a.lspm.CommandOverride["clangd"]; got != "/usr/bin/clangd" {
		t.Fatalf("after restrict clangd override = %q, want global /usr/bin/clangd", got)
	}
}
