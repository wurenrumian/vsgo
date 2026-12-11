package app

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
)

func shrinkAutoSaveDelay(t *testing.T, d time.Duration) {
	t.Helper()
	old := autoSaveDelay
	autoSaveDelay = d
	t.Cleanup(func() { autoSaveDelay = old })
}

func setAutoSave(t *testing.T, a *App, mode string) {
	t.Helper()
	raw, err := json.Marshal(mode)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setUserPref("autoSave", raw); err != nil {
		t.Fatal(err)
	}
}

// waitAutoSave polls cond while pumping the tester, whose Advance runs
// posted (UI-thread) work queued by the bg timer.
func waitAutoSave(t *testing.T, tt *ui.Tester, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

// typeTextAutoSave mimics the real editor order: OnInput fires before
// the edit lands in the buffer.
func typeTextAutoSave(t *testing.T, d *buffers.Doc, text string) {
	t.Helper()
	if d.State == nil || d.State.OnInput == nil {
		t.Fatal("doc editor not wired (OnInput nil)")
	}
	d.State.OnInput(editor.InputEvent{Kind: editor.InputText, Text: text})
	end := len(d.Buffer.String())
	d.Buffer.Edit(editor.Edit{Start: end, End: end, Text: text})
	if !d.Buffer.Modified() {
		t.Fatal("doc not dirty after edit")
	}
}

func TestAutoSaveAfterDelaySaves(t *testing.T) {
	shrinkAutoSaveDelay(t, 40*time.Millisecond)
	a, tt, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "afterDelay")
	d := a.openRel("a.txt", nil, false)
	if d == nil {
		t.Fatal("openRel returned nil")
	}
	typeTextAutoSave(t, d, "edited\n")
	waitAutoSave(t, tt, func() bool { return !d.Buffer.Modified() }, "afterDelay did not save")
	if got := diskText(t, dir, "a.txt"); got != "hello\nedited\n" {
		t.Fatalf("disk = %q, want saved buffer", got)
	}
	if a.autoSaveTimer != nil {
		t.Fatal("pending timer not cleared after save")
	}
}

func TestAutoSaveOffDoesNotSave(t *testing.T) {
	shrinkAutoSaveDelay(t, 40*time.Millisecond)
	a, tt, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	// Default is off; also cover the explicit user setting.
	setAutoSave(t, a, "off")
	d := a.openRel("a.txt", nil, false)
	typeTextAutoSave(t, d, "edited\n")
	if a.autoSaveTimer != nil {
		t.Fatal("off mode scheduled a timer")
	}
	tt.Advance(200 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	tt.Advance(20 * time.Millisecond)
	if !d.Buffer.Modified() {
		t.Fatal("off mode saved the doc")
	}
	if got := diskText(t, dir, "a.txt"); got != "hello\n" {
		t.Fatalf("disk = %q, want unchanged", got)
	}
}

func TestAutoSaveOnFocusChangeOnActivateTab(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n", "b.txt": "world\n"})
	setAutoSave(t, a, "onFocusChange")
	d := dirtyDoc(t, a, "a.txt", "edited\n")
	if b := a.openRel("b.txt", nil, false); b == nil {
		t.Fatal("openRel b.txt returned nil")
	}
	a.activateTab("a.txt")
	a.activateTab("b.txt")
	if d.Buffer.Modified() {
		t.Fatal("onFocusChange did not save previous doc on activateTab")
	}
	if got := diskText(t, dir, "a.txt"); got != "hello\nedited\n" {
		t.Fatalf("disk = %q, want saved buffer", got)
	}
}

func TestAutoSaveOnFocusChangeOnFocusPane(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n", "b.txt": "world\n"})
	setAutoSave(t, a, "onFocusChange")
	d := dirtyDoc(t, a, "a.txt", "edited\n")
	_ = a.openRel("b.txt", nil, false)
	a.splitEditorRight() // right = b.txt copy
	a.focusPane(0)
	a.activateTab("a.txt")
	if a.focusedPanePeek() != 0 {
		t.Fatalf("focused pane = %d, want 0", a.focusedPanePeek())
	}
	a.focusPane(1)
	if d.Buffer.Modified() {
		t.Fatal("onFocusChange did not save previous pane doc on focusPane")
	}
	if got := diskText(t, dir, "a.txt"); got != "hello\nedited\n" {
		t.Fatalf("disk = %q, want saved buffer", got)
	}
}
func TestAutoSaveSkipsIneligibleDocs(t *testing.T) {
	a, _, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "afterDelay")
	d := a.openRel("a.txt", nil, false)
	if !a.autoSaveEligible(d) {
		t.Fatal("plain local doc not eligible")
	}
	if a.autoSaveEligible(nil) {
		t.Fatal("nil doc eligible")
	}

	a.newUntitledFile()
	untitled := a.activeDoc()
	if untitled == nil || !untitled.Untitled() {
		t.Fatalf("untitled doc = %+v", untitled)
	}
	if a.autoSaveEligible(untitled) {
		t.Fatal("untitled doc eligible")
	}
	a.noteAutoSaveInput(untitled)
	if a.autoSaveTimer != nil {
		t.Fatal("untitled doc scheduled a timer")
	}

	extAbs := filepath.Join(dir, "..", "outside.txt")
	ext, err := a.bufs.OpenExternal(extAbs, []byte("ext\n"), 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if a.autoSaveEligible(ext) {
		t.Fatal("external doc eligible")
	}
	a.noteAutoSaveInput(ext)
	if a.autoSaveTimer != nil {
		t.Fatal("external doc scheduled a timer")
	}

	for name, mutate := range map[string]func(){
		"truncated": func() { d.Truncated = true },
		"image":     func() { d.IsImage = true },
		"binary":    func() { d.IsBinary = true },
		"readonly":  func() { d.State.ReadOnly = true },
	} {
		mutate()
		if a.autoSaveEligible(d) {
			t.Fatalf("%s doc eligible", name)
		}
		d.Truncated, d.IsImage, d.IsBinary = false, false, false
		if d.State != nil {
			d.State.ReadOnly = false
		}
	}

	// A doc from another manager is not owned by the active bundle.
	otherMgr := buffers.NewManager(a.bufs.Transport())
	other, err := otherMgr.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if a.autoSaveEligible(other) {
		t.Fatal("doc from another bundle eligible")
	}
}

func TestAutoSaveSwitchToOffStopsPending(t *testing.T) {
	shrinkAutoSaveDelay(t, 250*time.Millisecond)
	a, tt, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "afterDelay")
	d := a.openRel("a.txt", nil, false)
	typeTextAutoSave(t, d, "edited\n")
	if a.autoSaveTimer == nil {
		t.Fatal("afterDelay did not schedule a timer")
	}
	setAutoSave(t, a, "off")
	if a.autoSaveTimer != nil {
		t.Fatal("switching to off kept the pending timer")
	}
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !d.Buffer.Modified() {
		t.Fatal("doc saved after switching autosave off")
	}
	if got := diskText(t, dir, "a.txt"); got != "hello\n" {
		t.Fatalf("disk = %q, want unchanged", got)
	}
}

func TestAutoSaveNavigationAfterEditStillSaves(t *testing.T) {
	shrinkAutoSaveDelay(t, 60*time.Millisecond)
	a, tt, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "afterDelay")
	d := a.openRel("a.txt", nil, false)
	typeTextAutoSave(t, d, "edited\n")
	// A navigation key arrives before the timer fires: it must reschedule,
	// not cancel, the pending save for the edit that already landed.
	d.State.OnInput(editor.InputEvent{Kind: editor.InputKeyDown, Key: ui.KeyRight})
	waitAutoSave(t, tt, func() bool { return !d.Buffer.Modified() }, "navigation canceled the pending save")
	if got := diskText(t, dir, "a.txt"); got != "hello\nedited\n" {
		t.Fatalf("disk = %q, want saved buffer", got)
	}
}

func TestAutoSavePanelShowsOffByDefault(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	if got := decodeStringRaw(a.panelEffectiveRaw("autoSave")); got != "off" {
		t.Fatalf("panel autoSave = %q, want off", got)
	}
	setAutoSave(t, a, "afterDelay")
	if got := decodeStringRaw(a.panelEffectiveRaw("autoSave")); got != "afterDelay" {
		t.Fatalf("panel autoSave = %q, want afterDelay", got)
	}
}

func TestAutoSaveWatchedMergeCopiesModeAndCancelsTimer(t *testing.T) {
	shrinkAutoSaveDelay(t, 250*time.Millisecond)
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "afterDelay")
	d := a.openRel("a.txt", nil, false)
	typeTextAutoSave(t, d, "edited\n")
	if a.autoSaveTimer == nil {
		t.Fatal("afterDelay did not schedule a timer")
	}
	a.mergePrefsFromLoaded(Settings{AutoSave: "off"})
	a.applySettingsKey("autoSave")
	if a.settings.AutoSave != "off" {
		t.Fatalf("merged AutoSave = %q, want off", a.settings.AutoSave)
	}
	if a.autoSaveTimer != nil {
		t.Fatal("watched off change kept the pending timer")
	}
}

func TestAutoSaveUnknownNormalizesToOff(t *testing.T) {
	a, _, _ := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "bogus")
	if a.settings.AutoSave != "" {
		t.Fatalf("settings.AutoSave = %q, want empty", a.settings.AutoSave)
	}
	if got := a.effectiveAutoSave(); got != "off" {
		t.Fatalf("effectiveAutoSave = %q, want off", got)
	}
	a.settings.AutoSave = "bogus"
	if got := a.effectiveAutoSave(); got != "off" {
		t.Fatalf("effectiveAutoSave(bogus) = %q, want off", got)
	}
	for _, tc := range []struct{ in, want string }{
		{"", "off"}, {"off", "off"}, {"afterDelay", "afterDelay"}, {"onFocusChange", "onFocusChange"},
	} {
		a.settings.AutoSave = tc.in
		if got := a.effectiveAutoSave(); got != tc.want {
			t.Errorf("effectiveAutoSave(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	f, ok := fieldOf("autoSave")
	if !ok || f.Category != settingsCategoryEditor || f.Kind != settingsKindEnum || f.Folder {
		t.Errorf("autoSave schema row = %+v ok=%v", f, ok)
	}
	if len(f.Options) != 3 || f.Options[0] != "off" || f.Options[1] != "afterDelay" || f.Options[2] != "onFocusChange" {
		t.Errorf("autoSave options = %v", f.Options)
	}
}

func TestAutoSaveConflictCancelDoesNotRetry(t *testing.T) {
	shrinkAutoSaveDelay(t, 40*time.Millisecond)
	a, tt, dir := openBatch20App(t, map[string]string{"a.txt": "hello\n"})
	setAutoSave(t, a, "afterDelay")
	calls := 0
	a.saveConflictDialog = func(string) int { calls++; return saveConflictCancel }
	d := a.openRel("a.txt", nil, false)
	typeTextAutoSave(t, d, "edited\n")
	externalRewrite(t, dir, d, "external\n")
	waitAutoSave(t, tt, func() bool { return calls >= 1 }, "save conflict dialog not shown")
	// Give any (buggy) retry loop room to call again.
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt.Advance(20 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if calls != 1 {
		t.Fatalf("conflict dialog calls = %d, want exactly 1 (no retry)", calls)
	}
	if !d.Buffer.Modified() {
		t.Fatal("doc unexpectedly clean after conflict cancel")
	}
	if got := diskText(t, dir, "a.txt"); got != "external\n" {
		t.Fatalf("disk = %q, want external content untouched", got)
	}
}
