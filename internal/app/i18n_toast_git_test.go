package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
)

func TestGitToastZhHans(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")

	var toasts []string
	capture := func() {
		a.toast = func(msg string) { toasts = append(toasts, msg) }
		if ew := a.activeEditorWindow; ew != nil {
			ew.toast = a.toast
		}
	}
	capture()

	a.gitStageRel("", true)
	if len(toasts) != 1 || toasts[0] != "Select a file in Source Control first." {
		t.Fatalf("en git toast = %q", toasts)
	}
	if got := gitErrorText(errors.New("boom")); got != "git: boom" {
		t.Fatalf("en gitErrorText = %q", got)
	}

	tt.SetLocale("zh-Hans")
	toasts = nil
	capture()
	a.gitStageRel("", true)
	if len(toasts) != 1 || toasts[0] != "请先在源代码管理中选择一个文件。" {
		t.Fatalf("zh git toast = %q", toasts)
	}
	if got := gitErrorText(fmt.Errorf("x: %w", gitsvc.ErrNoRemote)); got != "git：未配置远程仓库" {
		t.Fatalf("zh gitErrorText no-remote = %q", got)
	}
	if got := locales.In("zh-Hans").ToastGitSwitchedTo("main"); got != "已切换到 main" {
		t.Fatalf("zh switched toast = %q", got)
	}
	if got := locales.In("zh-Hans").ToastGitError("boom"); got != "git：boom" {
		t.Fatalf("zh git error toast = %q", got)
	}
}

func TestDeleteConfirmDialogZhHans(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")

	if got := deleteConfirmMessage("sub/x.txt", true); got != "Move sub/x.txt to the Recycle Bin?" {
		t.Fatalf("en recycle confirm = %q", got)
	}
	if got := deleteConfirmMessageRemote("sub/x.txt"); got != "Move sub/x.txt to the trash?" {
		t.Fatalf("en remote trash confirm = %q", got)
	}

	tt.SetLocale("zh-Hans")
	if got, want := deleteConfirmMessage("sub/x.txt", true), "将 sub/x.txt 移到回收站？"; got != want {
		t.Fatalf("zh recycle confirm = %q, want %q", got, want)
	}
	if got, want := deleteConfirmMessageRemote("sub/x.txt"), "将 sub/x.txt 移到回收站？"; got != want {
		t.Fatalf("zh remote trash confirm = %q, want %q", got, want)
	}

	var gotMsg, gotLabel string
	a.confirmDialog = func(message, okLabel string) bool {
		gotMsg, gotLabel = message, okLabel
		return false
	}
	if confirmPermanentDelete(a, locales.DialogRemoteTrashUnavailable("x.txt")) {
		t.Fatal("confirm seam returned true, want false")
	}
	if want := "远程回收站不可用。\n永久删除 x.txt？"; gotMsg != want {
		t.Fatalf("zh permanent-delete dialog body = %q, want %q", gotMsg, want)
	}
	if gotLabel != "永久删除" {
		t.Fatalf("zh permanent-delete button = %q, want 永久删除", gotLabel)
	}
}

func TestReplacePluralZhEn(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	if got := en.ToastSearchReplaced("1", 1); got != "Replaced 1 match in 1 file" {
		t.Fatalf("en replaced 1/1 = %q", got)
	}
	if got := en.ToastSearchReplaced("5", 1); got != "Replaced 5 match in 1 file" {
		t.Fatalf("en replaced 5/1 = %q", got)
	}
	if got := en.ToastSearchReplaced("5", 3); got != "Replaced 5 matches in 3 files" {
		t.Fatalf("en replaced 5/3 = %q", got)
	}
	if got := zh.ToastSearchReplaced("1", 1); got != "已在 1 个文件中替换 1 处匹配" {
		t.Fatalf("zh replaced 1/1 = %q", got)
	}
	if got := zh.ToastSearchReplaced("5", 3); got != "已在 3 个文件中替换 5 处匹配" {
		t.Fatalf("zh replaced 5/3 = %q", got)
	}
	if got := en.DialogReplaceClosedFiles(1); got != "1 closed file will be written to disk directly." {
		t.Fatalf("en closed files 1 = %q", got)
	}
	if got := en.DialogReplaceClosedFiles(4); got != "4 closed files will be written to disk directly." {
		t.Fatalf("en closed files 4 = %q", got)
	}
	if got := zh.DialogReplaceClosedFiles(4); got != "4 个已关闭文件将直接写入磁盘。" {
		t.Fatalf("zh closed files 4 = %q", got)
	}
	wantHint := "Regex mode: RE2 syntax (search uses rg's PCRE); $1/${name} expand in the replacement. Matching is per line."
	if got := en.DialogReplaceRegexHint("${name}"); got != wantHint {
		t.Fatalf("en regex hint = %q", got)
	}

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	sum := replaceAllSummary{Total: 2, Files: 3, Skipped: 1, Failed: 2}
	if got := sum.toastText(); got != "Replaced 2 matches in 3 files; skipped 1, failed 2" {
		t.Fatalf("en summary toast = %q", got)
	}
	tt.SetLocale("zh-Hans")
	got := sum.toastText()
	if !strings.HasPrefix(got, "已在 3 个文件中替换 2 处匹配") || !strings.Contains(got, "已跳过 1 个") || !strings.Contains(got, "失败 2 个") {
		t.Fatalf("zh summary toast = %q", got)
	}
}
