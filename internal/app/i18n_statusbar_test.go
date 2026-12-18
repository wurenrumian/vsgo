package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

func TestStatusBarTextZhHans(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")

	d := newStatusBarDoc("hello world")
	if got := lnColText(d); got != "Ln 1, Col 1" {
		t.Fatalf("en lnColText = %q, want %q", got, "Ln 1, Col 1")
	}
	if got := indentLabel(d); got != "Spaces: 4" {
		t.Fatalf("en indentLabel = %q, want %q", got, "Spaces: 4")
	}

	tt.SetLocale("zh-Hans")
	if got := lnColText(d); got != "第 1 行，第 1 列" {
		t.Fatalf("zh lnColText = %q, want %q", got, "第 1 行，第 1 列")
	}
	d.State.Select(0, 5)
	if got := lnColText(d); got != "第 1 行，第 6 列 （已选 5 个字符）" {
		t.Fatalf("zh lnColText selected = %q", got)
	}
	if got := indentLabel(d); got != "空格：4" {
		t.Fatalf("zh indentLabel = %q, want %q", got, "空格：4")
	}
	if got := locales.StatusProblemsTooltip("Ctrl+Shift+M"); got != "问题（Ctrl+Shift+M）" {
		t.Fatalf("zh problems tooltip = %q", got)
	}
}

func TestPickerTextZhHans(t *testing.T) {
	a, tt := openViewsApp(t, writeViewsFixture(t))
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	a.openFilesPicker()
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("按名称搜索文件"); !ok {
		t.Fatalf("zh picker placeholder missing; texts=%q", tt.Texts())
	}
	a.pickerQuery.Set("zzz-no-match-56")
	if !pollUntil(tt, func() bool { return tt.HasText("没有匹配的文件") }) {
		t.Fatalf("zh picker empty state missing; texts=%q", tt.Texts())
	}
	if !tt.HasText("0 个结果") {
		t.Fatalf("zh picker results count missing; texts=%q", tt.Texts())
	}
}

func TestSettingsEnumLabelLocaleAndFallback(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")

	enCases := []struct{ key, val, want string }{
		{"locale", "", "Follow System"},
		{"locale", "en", "English"},
		{"locale", "zh-Hans", "简体中文"},
		{"uiDensity", "", "Follow System"},
		{"uiDensity", "comfortable", "Comfortable"},
		{"uiDensity", "compact", "Compact"},
		{"autoSave", "off", "Off"},
		{"autoSave", "afterDelay", "After Delay"},
		{"autoSave", "onFocusChange", "On Focus Change"},
		{"searchOpenMode", "side", "Side Pane"},
		{"searchOpenMode", "float", "Floating Preview Tab"},
		{"locale", "xx", "xx"},
		{"unknownKey", "raw", "raw"},
	}
	for _, tc := range enCases {
		if got := settingsEnumLabel(tc.key, tc.val); got != tc.want {
			t.Errorf("en settingsEnumLabel(%q,%q) = %q, want %q", tc.key, tc.val, got, tc.want)
		}
	}

	tt.SetLocale("zh-Hans")
	zhCases := []struct{ key, val, want string }{
		{"locale", "", "跟随系统"},
		{"locale", "en", "English"},
		{"locale", "zh-Hans", "简体中文"},
		{"uiDensity", "compact", "紧凑"},
		{"autoSave", "afterDelay", "延迟后"},
		{"searchOpenMode", "side", "侧栏分屏"},
		{"searchOpenMode", "float", "浮动标签页"},
		{"autoSave", "bogus", "bogus"},
	}
	for _, tc := range zhCases {
		if got := settingsEnumLabel(tc.key, tc.val); got != tc.want {
			t.Errorf("zh settingsEnumLabel(%q,%q) = %q, want %q", tc.key, tc.val, got, tc.want)
		}
	}
}
