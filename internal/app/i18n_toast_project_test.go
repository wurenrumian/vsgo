package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

func TestToastProjectZhHansRemoteOpenAndSave(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	var got []string
	a.toast = func(m string) { got = append(got, m) }

	if _, ok := a.remoteFolderTarget(""); ok {
		t.Fatal("empty remote folder target unexpectedly ok")
	}
	if len(got) != 1 || got[0] != "open remote folder: no folder selected" {
		t.Fatalf("en remote open toast = %q, want %q", got, "open remote folder: no folder selected")
	}

	tt.SetLocale("zh-Hans")
	a.toast = func(m string) { got = append(got, m) }
	got = nil
	if _, ok := a.remoteFolderTarget(""); ok {
		t.Fatal("empty remote folder target unexpectedly ok in zh-Hans")
	}
	if len(got) != 1 || got[0] != "打开远程文件夹：未选择文件夹" {
		t.Fatalf("zh-Hans remote open toast = %q, want %q", got, "打开远程文件夹：未选择文件夹")
	}

	got = nil
	a.toastError(locales.ToastSaveError("boom"))
	if len(got) != 1 || got[0] != "保存：boom" {
		t.Fatalf("zh-Hans save toast = %q, want %q", got, "保存：boom")
	}
	if got := locales.In("en").ToastSaveError("boom"); got != "save: boom" {
		t.Errorf("en save error = %q, want %q", got, "save: boom")
	}
}

func TestToastKeptProjectsPluralZhEn(t *testing.T) {
	en := locales.In("en")
	if got := en.ToastKeptProjectsUnsaved(1); got != "Kept 1 project(s) with unsaved changes." {
		t.Errorf("en kept 1 = %q, want %q", got, "Kept 1 project(s) with unsaved changes.")
	}
	if got := en.ToastKeptProjectsUnsaved(3); got != "Kept 3 project(s) with unsaved changes." {
		t.Errorf("en kept 3 = %q, want %q", got, "Kept 3 project(s) with unsaved changes.")
	}
	zh := locales.In("zh-Hans")
	if got := zh.ToastKeptProjectsUnsaved(1); got != "已保留 1 个含未保存更改的项目。" {
		t.Errorf("zh kept 1 = %q, want %q", got, "已保留 1 个含未保存更改的项目。")
	}
	if got := zh.ToastKeptProjectsUnsaved(3); got != "已保留 3 个含未保存更改的项目。" {
		t.Errorf("zh kept 3 = %q, want %q", got, "已保留 3 个含未保存更改的项目。")
	}
	if got := locales.In("xx-YY").ToastKeptProjectsUnsaved(3); got != "Kept 3 project(s) with unsaved changes." {
		t.Errorf("unknown-locale fallback = %q, want en", got)
	}
}

func TestDialogCloseRemoteZhHans(t *testing.T) {
	en := locales.In("en")
	if got := en.DialogCloseRemote(); got != "Close Remote" {
		t.Errorf("en dialog okLabel = %q, want %q", got, "Close Remote")
	}
	if got := en.DialogCloseRemoteProject(); got != "Close the remote project? Unsaved changes will be discarded." {
		t.Errorf("en dialog message = %q, want %q", got, "Close the remote project? Unsaved changes will be discarded.")
	}

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	if got := locales.DialogCloseRemote(); got != "关闭远程" {
		t.Errorf("zh-Hans dialog okLabel = %q, want %q", got, "关闭远程")
	}
	if got := locales.DialogCloseRemoteProject(); got != "关闭远程项目？未保存的更改将被丢弃。" {
		t.Errorf("zh-Hans dialog message = %q, want %q", got, "关闭远程项目？未保存的更改将被丢弃。")
	}
}

func TestToastProjectEnglishVerbatimSamples(t *testing.T) {
	en := locales.In("en")
	cases := map[string]string{
		en.ToastSettingsError("themeMode", "boom"):           "Settings: themeMode: boom",
		en.ToastLargeFileSlowOpen("a.go", "12"):              "a.go is large (12 MiB) and may open slowly.",
		en.ToastSaveStepFailed("Format Document", "boom"):    "Save: Format Document failed, saved without it: boom",
		en.ToastReopenedInWindow("a.go", "Window 2"):         "Reopened a.go in Window 2.",
		en.DialogSaveConflictChanged("a.go"):                 "a.go changed on disk since it was opened.",
		en.ToastPrefixError("gopls", "boom"):                 "gopls: boom",
		en.ToastRemoteDocDeletedReopenFailed("a.go", "boom"): "a.go was deleted on the remote host; recreated with your unsaved changes but reopening failed: boom",
		en.ToastOpenRemoteFolderPasswordNotSaved("/tmp/x"):   "open remote folder: this session used a password that is not saved; enter it in the SSH panel to open /tmp/x.",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("en sample = %q, want %q", got, want)
		}
	}
}
