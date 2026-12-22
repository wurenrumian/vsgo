package app

import (
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

func TestPickerFocusRingAttr(t *testing.T) {
	on := s.Resolve(pickerFocusRingAttr(true))
	if on.BorderWidth() != 1 {
		t.Errorf("selected ring width = %v, want 1", on.BorderWidth())
	}
	if on.BorderColor() != s.Palette.Accent {
		t.Errorf("selected ring color = %v, want theme Accent", on.BorderColor())
	}
	off := s.Resolve(pickerFocusRingAttr(false))
	if off.BorderWidth() != 0 {
		t.Errorf("unselected ring width = %v, want 0", off.BorderWidth())
	}
}

// Keyboard stepping moves the choice (and its ring); hovering a
// different row never chooses it, so the ring stays put.
func TestPickerKeyboardRingHoverDoesNotChoose(t *testing.T) {
	a, tt := openTreeApp(t)
	items := openFilesPickerPoll(t, a, tt)
	if len(items) < 3 {
		t.Fatalf("need 3+ picker items, got %d", len(items))
	}
	first := a.pickerSel.Peek()
	tt.Key(0, ui.KeyDown)
	tt.Advance(50 * time.Millisecond)
	second := a.pickerSel.Peek()
	if second == first || second != items[1].ID {
		t.Fatalf("Down moved selection to %q, want %q (first %q)", second, items[1].ID, first)
	}
	if err := tt.Hover(path.Base(items[2].Rel)); err != nil {
		t.Fatalf("hover third row: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	if got := a.pickerSel.Peek(); got != second {
		t.Fatalf("hover changed selection to %q, want %q (ring follows selection only)", got, second)
	}
	tt.Key(0, ui.KeyDown)
	tt.Advance(50 * time.Millisecond)
	if got := a.pickerSel.Peek(); got != items[2].ID {
		t.Fatalf("second Down selection = %q, want %q", got, items[2].ID)
	}
}

func TestPickerReopenRefocusesFilter(t *testing.T) {
	a, tt := openTreeApp(t)
	a.openRel("src/sub/deep.go", nil, false)
	tt.Advance(150 * time.Millisecond)
	openFilesPickerPoll(t, a, tt)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("picker did not close on Escape")
	}
	a.editorEl.Focus()
	tt.Advance(50 * time.Millisecond)
	if !a.editorEl.Focused() {
		t.Fatal("precondition: editor not focused after close")
	}
	a.openCommandsPicker()
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not reopen")
	}
	if !a.pickerInputEl.Focused() {
		t.Fatalf("filter not refocused on reopen (editorFocused=%v)", a.editorEl.Focused())
	}
}

func TestExplorerLoadingPaneAppearsAndClears(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	slow := &slowRemoteTransport{
		Transport: lt,
		listGate:  make(chan struct{}),
		listHit:   make(chan struct{}),
	}
	a := newPanelTestApp(t)
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return slow, nil
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	a.openRecentSSH(RecentProject{Kind: "ssh", Host: "slowbox", User: "dev", Root: dir})
	if !pollUntil(tt, func() bool {
		select {
		case <-slow.listHit:
			return true
		default:
			return false
		}
	}) {
		t.Fatal("prefetchTree never hit the gated List")
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Preparing remote files…") {
		t.Fatalf("loading pane missing while remote list gated; texts=%q", tt.Texts())
	}
	if tt.HasText("hello.go") {
		t.Fatalf("roots shown before gated list returned; texts=%q", tt.Texts())
	}
	close(slow.listGate)
	if !pollUntil(tt, func() bool { return tt.HasText("hello.go") }) {
		t.Fatalf("roots never appeared after gate opened; texts=%q", tt.Texts())
	}
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("Preparing remote files…") {
		t.Fatalf("loading pane still shown after load; texts=%q", tt.Texts())
	}
}

func TestExplorerEmptyPane(t *testing.T) {
	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	a.OpenProjectSoon(lt)
	tt := ui.NewTester(a.View, 1200, 800)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("This folder is empty") {
		t.Fatalf("empty pane missing for empty folder; texts=%q", tt.Texts())
	}
	if !tt.HasExactText("New File") || !tt.HasExactText("New Folder") {
		t.Fatalf("empty pane actions missing; texts=%q", tt.Texts())
	}
}

func TestSidebarOfflineBannerRetry(t *testing.T) {
	a, tt := openTreeApp(t)
	a.remoteHost.Set("dev@slowbox")
	a.remoteState.Set(remoteStateDisconnected)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("Disconnected from dev@slowbox") {
		t.Fatalf("offline banner text missing; texts=%q", tt.Texts())
	}
	if !tt.HasExactText("Retry") {
		t.Fatalf("offline banner Retry missing; texts=%q", tt.Texts())
	}
	a.remoteState.Set(remoteStateConnected)
	tt.Advance(100 * time.Millisecond)
	if tt.HasExactText("Retry") {
		t.Fatalf("Retry still shown while connected; texts=%q", tt.Texts())
	}
}

func TestSearchLoadingEmptyErrorPanes(t *testing.T) {
	a, tt := openTreeApp(t)
	a.activity.Set("search")
	tt.Advance(150 * time.Millisecond)
	a.search.query.Set("zzznotfound")
	a.search.running.Set(true)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Searching…") {
		t.Fatalf("searching pane missing while running; texts=%q", tt.Texts())
	}
	a.search.running.Set(false)
	a.search.ran.Set(true)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("No results found") {
		t.Fatalf("empty pane missing after ran with no hits; texts=%q", tt.Texts())
	}
	a.recordError("search: ripgrep (rg) not found on this machine; install rg to use Search")
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("ripgrep (rg) not found") {
		t.Fatalf("search error row missing; texts=%q", tt.Texts())
	}
	if tt.HasText("No results found") {
		t.Fatalf("empty pane shown alongside error row; texts=%q", tt.Texts())
	}
}

func TestSCMLoadingEmptyAndOffline(t *testing.T) {
	a, tt := openTreeApp(t)
	a.activity.Set("git")
	tt.Advance(200 * time.Millisecond)
	// Fixture folder is not a git repository.
	if !pollUntil(tt, func() bool { return tt.HasText("Not a git repository") }) {
		t.Fatalf("not-a-repo empty pane missing; texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("git-repo-error"); !ok {
		t.Fatalf("not-a-repo error badge missing; texts=%q", tt.Texts())
	}
	for _, unwanted := range []string{
		"Message for staged changes", "Amend", "Fetch", "Pull", "Push",
		"Changes (0)", "COMMITS", "No file selected",
	} {
		if tt.HasText(unwanted) {
			t.Fatalf("not-a-repo view still shows %q; texts=%q", unwanted, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Refresh git status"); !ok {
		t.Fatal("not-a-repo view lost the refresh action")
	}
	a.gitState.loading.Set(true)
	tt.Advance(100 * time.Millisecond)
	if !tt.HasText("Loading git status…") {
		t.Fatalf("git loading pane missing; texts=%q", tt.Texts())
	}
	if tt.HasText("Not a git repository") {
		t.Fatalf("not-a-repo pane shown while loading; texts=%q", tt.Texts())
	}
	a.gitState.loading.Set(false)
	a.remoteHost.Set("dev@slowbox")
	a.remoteState.Set(remoteStateDisconnected)
	tt.Advance(150 * time.Millisecond)
	if !tt.HasExactText("Retry") {
		t.Fatalf("SCM offline banner Retry missing; texts=%q", tt.Texts())
	}
}
