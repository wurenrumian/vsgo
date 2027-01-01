package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func TestWSLPanelDialAndRestore(t *testing.T) {
	dir := t.TempDir()
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.listWSLDistros = func(context.Context) ([]string, error) { return []string{"Fedora-44"}, nil }
	var dials atomic.Int32
	var lastCfg transport.WSLConfig
	a.dialWSL = func(ctx context.Context, cfg transport.WSLConfig) (transport.Transport, error) {
		dials.Add(1)
		lastCfg = cfg
		return transport.NewLocal(dir)
	}
	tt.Advance(50 * time.Millisecond)

	items := addProjectPickItems()
	found := false
	for _, it := range items {
		if it.ID == "addproject-wsl" {
			found = true
		}
	}
	if !found {
		t.Fatalf("picker items missing addproject-wsl: %+v", items)
	}

	a.openWSLPanel()
	if !pollUntil(tt, func() bool { return len(a.wslDistros.Peek()) == 1 }) {
		t.Fatalf("distros not loaded; err=%q", a.wslErr.Peek())
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "Fedora-44") {
		t.Fatalf("panel texts missing distro: %q", texts)
	}
	if a.wslFormMode() {
		t.Fatal("panel opened in form mode, want distro list")
	}

	a.fillWSLFromDistro("Fedora-44")
	if !a.wslFormMode() || a.wslDistro.Peek() != "Fedora-44" {
		t.Fatalf("form not prefilled: form=%v distro=%q", a.wslFormMode(), a.wslDistro.Peek())
	}
	a.connectWSL()
	waitRemoteState(t, tt, a, remoteStateConnected)
	if dials.Load() != 1 {
		t.Fatalf("dials = %d, want 1", dials.Load())
	}
	if !a.remoteCfg.isWSL() || a.remoteCfg.WSL.Distro != "Fedora-44" || lastCfg.Distro != "Fedora-44" {
		t.Fatalf("remoteCfg = %+v lastCfg=%+v", a.remoteCfg, lastCfg)
	}
	if a.wslOpen.Peek() {
		t.Fatal("panel still open after connect")
	}
	if a.activeBundle == nil || a.activeBundle.t == nil || a.activeBundle.t.RootAbs() != dir {
		t.Fatalf("active bundle not built on the dialed transport: %+v", a.activeBundle)
	}
	recs := a.settings.Recent
	if len(recs) == 0 || recs[0].Kind != "wsl" || recs[0].Distro != "Fedora-44" || recs[0].IdentityKey() == "" {
		t.Fatalf("recents = %+v", recs)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, a.remoteHost.Peek()) {
		t.Fatalf("titlebar missing host chip: %q", texts)
	}
	// Reopen from recents: a fresh dial of the saved profile.
	a.openProjectLocal(dir)
	tt.Advance(50 * time.Millisecond)
	a.openRecentProject(recs[0])
	waitRemoteState(t, tt, a, remoteStateConnected)
	if dials.Load() != 2 {
		t.Fatalf("dials after recent reopen = %d, want 2", dials.Load())
	}
	if !a.remoteCfg.isWSL() {
		t.Fatalf("recent reopen lost wsl kind: %+v", a.remoteCfg)
	}
	// The panel lists the saved profile as a recent row.
	a.openWSLPanel()
	tt.Advance(50 * time.Millisecond)
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, wslRecentLabel(recs[0])) {
		t.Fatalf("panel list missing recent row %q: %q", wslRecentLabel(recs[0]), texts)
	}
	a.fillWSLFromRecent(recs[0])
	if !a.wslFormMode() || a.wslRoot.Peek() != recs[0].Root {
		t.Fatalf("recent fill: form=%v root=%q", a.wslFormMode(), a.wslRoot.Peek())
	}
	a.closeWSLPanel()
}

func TestWSLPanelFolderBrowser(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "work", "proj")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	a.listWSLDistros = func(context.Context) ([]string, error) { return []string{"Fedora-44"}, nil }
	a.dialWSL = func(ctx context.Context, cfg transport.WSLConfig) (transport.Transport, error) {
		return transport.NewLocal(dir)
	}
	tt.Advance(50 * time.Millisecond)

	a.openWSLPanel()
	if !pollUntil(tt, func() bool { return len(a.wslDistros.Peek()) == 1 }) {
		t.Fatalf("distros not loaded; err=%q", a.wslErr.Peek())
	}
	a.fillWSLFromDistro("Fedora-44")
	a.openWSLBrowser()
	if !pollUntil(tt, func() bool {
		for _, e := range a.wslBrowse.entries.Peek() {
			if e.Name == "work" {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("browser entries = %+v err=%q", a.wslBrowse.entries.Peek(), a.wslBrowse.err.Peek())
	}
	if a.wslRoot.Peek() != "" {
		t.Fatalf("initial load wrote root: %q", a.wslRoot.Peek())
	}
	a.navigateWSLBrowser("work")
	wantWork := filepath.Join(dir, "work")
	if !pollUntil(tt, func() bool { return a.wslRoot.Peek() == wantWork }) {
		t.Fatalf("root after navigate = %q, want %q", a.wslRoot.Peek(), wantWork)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "proj") {
		t.Fatalf("browser view missing child folder: %q", texts)
	}
	a.navigateWSLBrowser("..")
	if !pollUntil(tt, func() bool { return a.wslRoot.Peek() == dir }) {
		t.Fatalf("root after up = %q, want %q", a.wslRoot.Peek(), dir)
	}
	a.closeWSLBrowser()
	tt.Advance(50 * time.Millisecond)
	if a.wslBrowse.open.Peek() || a.wslBrowseT != nil {
		t.Fatalf("browser not closed: open=%v t=%v", a.wslBrowse.open.Peek(), a.wslBrowseT)
	}
	if a.wslRoot.Peek() != dir {
		t.Fatalf("closing browser dropped the chosen folder: %q", a.wslRoot.Peek())
	}
	// Connect uses the folder chosen in the browser.
	a.connectWSL()
	waitRemoteState(t, tt, a, remoteStateConnected)
	if a.remoteCfg.WSL.Root != dir {
		t.Fatalf("dialed root = %q, want %q", a.remoteCfg.WSL.Root, dir)
	}
}

func TestWSLStubBundleReconnect(t *testing.T) {
	dir := t.TempDir()
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	var dials atomic.Int32
	a.dialWSL = func(ctx context.Context, cfg transport.WSLConfig) (transport.Transport, error) {
		dials.Add(1)
		return transport.NewLocal(dir)
	}
	tt.Advance(50 * time.Millisecond)
	a.seedStubsDone = false
	a.seedStubsFrom([]RecentProject{{Kind: "wsl", Distro: "Fedora-44", Root: dir}})
	if len(a.bundles) != 1 {
		t.Fatalf("bundles = %d, want 1 stub", len(a.bundles))
	}
	b := a.bundles[0]
	if b.built || b.key != wslSessionKey("Fedora-44", "", dir) {
		t.Fatalf("stub key=%q built=%v", b.key, b.built)
	}
	a.activateBundle(b)
	waitRemoteState(t, tt, a, remoteStateConnected)
	if dials.Load() != 1 || b.t == nil || !b.built {
		t.Fatalf("stub dials = %d, built=%v", dials.Load(), b.built)
	}
	if a.activeBundle != b || !a.remoteCfg.isWSL() {
		t.Fatalf("stub not activated as wsl: active=%v cfg=%+v", a.activeBundle == b, a.remoteCfg)
	}
}
