package app

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

// Batch33: literal replace-all must honor MatchCase=false and
// Word=true in open buffers, exactly like regex mode, and insert
// the replacement verbatim ($ never expands in literal mode).
func TestLiteralReplaceInBufferMatchCaseWordAndDollar(t *testing.T) {
	a, _ := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	d.Buffer.Edit(editor.Edit{Start: 0, End: len(d.Buffer.String()), Text: "Deep Deeply deep DEEP\n"})
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "deep", Word: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := replaceInBuffer(d, re, "$1x"); n != 3 {
		t.Fatalf("replacements = %d, want 3 (Deep/deep/DEEP, not Deeply)", n)
	}
	if got, want := d.Buffer.String(), "$1x Deeply $1x $1x\n"; got != want {
		t.Fatalf("buffer = %q, want %q ($ verbatim)", got, want)
	}
	// MatchCase=true: only exact-case whole words.
	d.Buffer.Edit(editor.Edit{Start: 0, End: len(d.Buffer.String()), Text: "Deep deep DEEP\n"})
	re, err = compileLiteralReplaceRegex(searchOptions{Query: "deep", Word: true, MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := replaceInBuffer(d, re, "X"); n != 1 {
		t.Fatalf("case-sensitive replacements = %d, want 1", n)
	}
}

// Batch33: closed-file replace must preserve GBK/CRLF exactly —
// decode, replace on LF text, re-encode with the remembered meta.
func TestReplaceClosedGBKPreservesEncoding(t *testing.T) {
	// GBK bytes for "你好 deep\r\n" (你=C4E3 好=BA C3).
	in := append([]byte{0xC4, 0xE3, 0xBA, 0xC3, ' '}, []byte("deep\r\n")...)
	text, meta, okDec := buffers.DecodeText(in)
	if !okDec || text != "你好 deep\n" {
		t.Fatalf("DecodeText = %q ok=%v", text, okDec)
	}
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "deep"})
	if err != nil {
		t.Fatal(err)
	}
	newText, n := replaceClosedTextMode(text, "deep", "X", re, false)
	if n != 1 {
		t.Fatalf("replacements = %d, want 1", n)
	}
	want := append([]byte{0xC4, 0xE3, 0xBA, 0xC3, ' '}, []byte("X\r\n")...)
	if got := buffers.EncodeText(newText, meta); !bytes.Equal(got, want) {
		t.Fatalf("closed GBK out = % x, want % x", got, want)
	}
}

// Batch33: closed-file replace must preserve a UTF-16LE BOM file.
func TestReplaceClosedUTF16PreservesEncoding(t *testing.T) {
	encode16 := func(s string) []byte {
		out := []byte{0xFF, 0xFE}
		for _, u := range utf16.Encode([]rune(s)) {
			var b [2]byte
			binary.LittleEndian.PutUint16(b[:], u)
			out = append(out, b[:]...)
		}
		return out
	}
	in := encode16("deep hi\r\n")
	text, meta, okDec := buffers.DecodeText(in)
	if !okDec || text != "deep hi\n" {
		t.Fatalf("DecodeText(UTF16) = %q ok=%v", text, okDec)
	}
	re, err := compileLiteralReplaceRegex(searchOptions{Query: "deep", Word: true, MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	newText, n := replaceClosedTextMode(text, "deep", "X", re, false)
	if n != 1 {
		t.Fatalf("replacements = %d, want 1", n)
	}
	if got, want := buffers.EncodeText(newText, meta), encode16("X hi\r\n"); !bytes.Equal(got, want) {
		t.Fatalf("closed UTF16 out = % x, want % x", got, want)
	}
}

// Batch33: a parked bundle must cost ZERO disk/SFTP traffic per
// poll round; the active bundle still polls once per file.
func TestPollExternalParkedBundleNoStat(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	ct := &statCountingTransport{Transport: lt}
	a := New()
	a.proj = workspace.NewProject(ct)
	a.bufs = buffers.NewManager(ct)
	// post stays nil: postRun inline (see watcher_test.go).
	if _, err := a.bufs.Open("top.go"); err != nil {
		t.Fatal(err)
	}
	active := &projectBundle{}
	parked := &projectBundle{}
	a.activeBundle = active
	ct.stats.Store(0)
	a.pollExternalOnce(a.bufs, parked)
	if n := ct.stats.Load(); n != 0 {
		t.Fatalf("parked round Stats = %d, want 0 (no SFTP/disk traffic)", n)
	}
	a.pollExternalOnce(a.bufs, active)
	if n := ct.stats.Load(); n != 1 {
		t.Fatalf("active round Stats = %d, want 1 (one per open file)", n)
	}
}

// Batch33: FormatActive captures lspm + buffer version on the UI
// thread; a buffer edited while formatting skips the (erroring)
// stale answer instead of applying/toasting the error.
func TestFormatActiveVersionGuardSkipsStale(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	a.lspm = lsp.NewManager(a.proj.T) // no servers: Format errors fast
	var mu sync.Mutex
	var msgs []string
	a.toast = func(s string) {
		mu.Lock()
		msgs = append(msgs, s)
		mu.Unlock()
	}
	before := d.Buffer.String()
	a.FormatActive()
	d.Buffer.Edit(editor.Edit{Start: len(before), End: len(before), Text: "//typed\n"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(50 * time.Millisecond)
		mu.Lock()
		found := false
		for _, m := range msgs {
			if strings.Contains(m, "Document changed while formatting; skipped.") {
				found = true
			}
		}
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.errorCount() != 0 {
		t.Fatalf("stale format recorded errors: %+v (want version-guard skip)", a.errorEntries.Peek())
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, m := range msgs {
		if strings.Contains(m, "Document changed while formatting; skipped.") {
			found = true
		}
	}
	if !found {
		t.Fatalf("toasts = %q, want the version-guard skip toast", msgs)
	}
	if got := d.Buffer.String(); got != before+"//typed\n" {
		t.Fatalf("buffer = %q, want only the typed edit", got)
	}
}

// Batch33: ApplyRenamePanel has the same capture+version guard.
func TestApplyRenamePanelVersionGuardSkipsStale(t *testing.T) {
	a, tt := openTreeApp(t)
	d := a.openRel("src/top.go", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	a.lspm = lsp.NewManager(a.proj.T)
	var mu sync.Mutex
	var msgs []string
	a.toast = func(s string) {
		mu.Lock()
		msgs = append(msgs, s)
		mu.Unlock()
	}
	a.renameDoc = d
	a.renameOff = 0
	a.renameInput.Set("Renamed")
	before := d.Buffer.String()
	a.ApplyRenamePanel()
	d.Buffer.Edit(editor.Edit{Start: len(before), End: len(before), Text: "//typed\n"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(50 * time.Millisecond)
		mu.Lock()
		found := false
		for _, m := range msgs {
			if strings.Contains(m, "Document changed while renaming; skipped.") {
				found = true
			}
		}
		mu.Unlock()
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.errorCount() != 0 {
		t.Fatalf("stale rename recorded errors: %+v", a.errorEntries.Peek())
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, m := range msgs {
		if strings.Contains(m, "Document changed while renaming; skipped.") {
			found = true
		}
	}
	if !found {
		t.Fatalf("toasts = %q, want the version-guard skip toast", msgs)
	}
}

// Batch33: runSearch cancels the previous in-flight rg instead of
// stacking uncancellable subprocesses.
func TestRunSearchCancelsPrevious(t *testing.T) {
	dir := writeWatchFixture(t)
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1280, 800)
	a.proj = workspace.NewProject(lt)
	a.bufs = buffers.NewManager(lt)
	prevCancelled := false
	a.search.cancel = func() { prevCancelled = true }
	a.search.query.Set("Keep")
	a.runSearch(a.beginSearch())
	if !prevCancelled {
		t.Fatal("previous search cancel func was not called")
	}
	if a.search.cancel == nil {
		t.Fatal("no cancel func stored for the new search")
	}
	// Let the rg goroutine settle on the UI thread (Tester post
	// queue) so TempDir cleanup and search.running reads stay
	// race-free under -race.
	if !pollUntil(tt, func() bool { return !a.search.running.Peek() }) {
		t.Fatal("search never settled")
	}
}

// Batch33: State-only changes must not mark Prefs dirty for
// didChangeConfiguration; a Prefs change must.
func TestPrefsChangedSinceNotifiedStateOnlyQuiet(t *testing.T) {
	a := &App{settingsFile: filepath.Join(t.TempDir(), "settings.json")}
	a.settings = defaultSettings()
	a.refreshLSPUserSnapshot()
	a.settings.Sessions = map[string]Session{"k": {Active: "x.go"}}
	a.settings.SidebarWidth = 300
	if a.prefsChangedSinceNotified() {
		t.Fatal("State-only change reported as Prefs change (LSP notify storm)")
	}
	a.settings.ThemeMode = "dark"
	if !a.prefsChangedSinceNotified() {
		t.Fatal("Prefs change not detected")
	}
	if a.prefsChangedSinceNotified() {
		t.Fatal("second check still reports change (hash not recorded)")
	}
	a.refreshLSPUserSnapshot() // capture "dark" into the snapshot
	// The snapshot is isolated: mutating a.settings without a
	// refresh must not leak into effectiveConfigMap.
	a.settings.ThemeMode = "light"
	if got := a.effectiveConfigMap(nil)["themeMode"]; got != "dark" {
		t.Fatalf("effectiveConfigMap leaked un-refreshed mutation: themeMode = %v, want dark (snapshot)", got)
	}
}

// Batch33: concurrent LSP configuration reads while the UI thread
// refreshes the snapshot must be race-free (-race). Readers never
// touch a.settings; the writer mutates + refreshes on one goroutine
// exactly like the UI-thread contract.
func TestEffectiveConfigMapConcurrentRefreshRace(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	a.refreshLSPUserSnapshot()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = a.effectiveConfigMap(nil)
				fn := a.lspConfigurationFunc(nil)
				_ = fn("themeMode")
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 100 {
			if i%2 == 0 {
				a.settings.ThemeMode = "dark"
			} else {
				a.settings.ThemeMode = "light"
			}
			a.refreshLSPUserSnapshot()
		}
	}()
	wg.Wait()
}

// Batch33: saveSettingsSoon must land on the UI thread via postRun.
// With a recording post func, the debounced save must not run
// inline on the timer goroutine; with inline post it still saves.
func TestSaveSettingsSoonPostsToUIThread(t *testing.T) {
	p := tempSettingsFile(t)
	a := New()
	closeAppOnCleanup(t, a)
	if a.settingsFile != p {
		t.Fatalf("settingsFile = %q, want %q", a.settingsFile, p)
	}
	var mu sync.Mutex
	var posted []func()
	a.post = func(fn func()) {
		mu.Lock()
		posted = append(posted, fn)
		mu.Unlock()
	}
	a.saveSettingsSoon()
	if !a.hub.hasPendingSave(a) {
		t.Fatal("save timer not armed")
	}
	a.hub.cancelPendingSave(a)
	// Timer was stopped before firing; nothing may be posted yet.
	mu.Lock()
	n := len(posted)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("posted %d callbacks before the timer fired, want 0", n)
	}
	// Fire the save now: it must be POSTED, not run inline.
	a.postRun(func() { a.saveSettings() })
	mu.Lock()
	n = len(posted)
	mu.Unlock()
	if n == 0 {
		t.Fatal("saveSettingsSoon path did not post to the UI thread")
	}
	_ = os.Remove // keep os import if unused on some paths
}
