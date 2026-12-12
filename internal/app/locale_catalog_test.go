package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"vsgo/internal/locales"
)

func readCatalog(t *testing.T, name string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "locales", name))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLocaleCatalogKeysMatch(t *testing.T) {
	en := readCatalog(t, "en.json")
	zh := readCatalog(t, "zh-Hans.json")
	if en["@@locale"] != "en" || zh["@@locale"] != "zh-Hans" {
		t.Fatalf("@@locale en=%q zh=%q", en["@@locale"], zh["@@locale"])
	}
	if len(en) != 126 || len(zh) != 126 {
		t.Fatalf("catalog sizes en=%d zh=%d, want 126 incl @@locale (125 messages)", len(en), len(zh))
	}
	for k := range en {
		zv, ok := zh[k]
		if !ok {
			t.Errorf("zh-Hans missing key %q", k)
		} else if zv == "" && k != "@@locale" {
			t.Errorf("zh-Hans key %q is empty", k)
		}
	}
	for k := range zh {
		if _, ok := en[k]; !ok {
			t.Errorf("en missing key %q", k)
		}
	}
}

var commandTitleSamples = map[string][2]string{
	"workbench.action.quickOpen":           {"Quick Open File…", "快速打开文件…"},
	"workbench.action.files.openFolder":    {"Open Folder…", "打开文件夹…"},
	"workbench.action.findInFiles":         {"Find in Files", "在文件中查找"},
	"git.fetch":                            {"Git: Fetch From All Remotes", "Git：从所有远程仓库获取"},
	"git.push":                             {"Git: Push", "Git：推送"},
	"workbench.view.explorer":              {"View: Show Explorer", "查看：显示资源管理器"},
	"workbench.view.scm":                   {"View: Show Source Control", "查看：显示源代码管理"},
	"workbench.action.openCrashLogFolder":  {"Help: Open Crash Log Folder", "帮助：打开崩溃日志文件夹"},
	"workbench.action.openSettings":        {"Preferences: Open Settings", "首选项：打开设置"},
	"workbench.action.remote.disconnect":   {"Remote: Disconnect from SSH Host", "远程：断开 SSH 主机连接"},
	"editor.action.formatDocument":         {"Format Document", "格式化文档"},
	"workbench.action.files.saveAll":       {"Save All", "保存全部"},
	"workbench.action.toggleProblemsPanel": {"View: Show Problems", "查看：显示问题面板"},
	"workbench.action.files.saveAs":        {"Save As…", "另存为…"},
}

func TestCommandTitlesEnglishVerbatim(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	cmds := a.commandList()
	if len(cmds) != 93 {
		t.Fatalf("command count = %d, want 93", len(cmds))
	}
	for id, want := range commandTitleSamples {
		c, ok := a.commandByID(id)
		if !ok {
			t.Errorf("command %q missing", id)
			continue
		}
		if c.Title != want[0] {
			t.Errorf("%s en title = %q, want old literal %q", id, c.Title, want[0])
		}
	}
}

func TestCommandTitlesZhHans(t *testing.T) {
	tags := recordLocaleSeam(t)
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	_ = a.commandList() // build and cache the en titles first

	a.settings.Locale = "zh-Hans"
	a.applyLocale()
	if len(*tags) == 0 || (*tags)[len(*tags)-1] != "zh-Hans" {
		t.Fatalf("setAppLocale seam tags = %q, want last zh-Hans", *tags)
	}
	if a.cmdCache != nil {
		t.Fatal("applyLocale did not drop the cached command list")
	}
	tt.SetLocale("zh-Hans")
	for id, want := range commandTitleSamples {
		c, ok := a.commandByID(id)
		if !ok {
			t.Errorf("command %q missing", id)
			continue
		}
		if c.Title != want[1] {
			t.Errorf("%s zh title = %q, want %q", id, c.Title, want[1])
		}
	}
	for _, c := range a.commandList() {
		key := "command_" + strings.ReplaceAll(c.ID, ".", "_")
		en := locales.Catalog.Format("en", key, nil)
		zh := locales.Catalog.Format("zh-Hans", key, nil)
		if en == "" || zh == "" || zh == en {
			t.Errorf("%s (%s): en=%q zh=%q, want non-empty distinct zh", c.ID, key, en, zh)
		}
		if got := locales.Catalog.Format("fr", key, nil); got != en {
			t.Errorf("%s unknown-locale fallback = %q, want en %q", c.ID, got, en)
		}
	}
}

func TestSettingsCategoryTitlesLocale(t *testing.T) {
	en := map[string]string{
		settingsCategoryAppearance: "Appearance",
		settingsCategoryEditor:     "Editor",
		settingsCategoryWindow:     "Window",
		settingsCategoryFonts:      "Fonts",
		settingsCategoryGit:        "Git",
		settingsCategoryGeneral:    "General",
	}
	for cat, want := range en {
		if got := settingsCategoryTitle(cat); got != want {
			t.Errorf("category %q en = %q, want %q", cat, got, want)
		}
	}
	if got := settingsCategoryTitle("bogus"); got != "Bogus" {
		t.Errorf("unknown category = %q, want capitalized fallback Bogus", got)
	}
	if got := settingsCategoryTitle(""); got != "" {
		t.Errorf("empty category = %q, want empty", got)
	}
	if got := locales.SettingsPanelTitle(); got != "Settings" {
		t.Errorf("panel title en = %q, want Settings", got)
	}
	if got := locales.In("xx-YY").SettingsCategoryAppearance(); got != "Appearance" {
		t.Errorf("unknown locale category = %q, want en fallback Appearance", got)
	}

	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	zh := map[string]string{
		settingsCategoryAppearance: "外观",
		settingsCategoryEditor:     "编辑器",
		settingsCategoryWindow:     "窗口",
		settingsCategoryFonts:      "字体",
		settingsCategoryGit:        "Git",
		settingsCategoryGeneral:    "常规",
	}
	for cat, want := range zh {
		if got := settingsCategoryTitle(cat); got != want {
			t.Errorf("category %q zh = %q, want %q", cat, got, want)
		}
	}
	if got := locales.SettingsPanelTitle(); got != "设置" {
		t.Errorf("panel title zh = %q, want 设置", got)
	}
	if got := locales.SettingsSearchResults(); got != "搜索结果" {
		t.Errorf("search results zh = %q, want 搜索结果", got)
	}
}

var settingsRowTitleCases = []struct{ key, en, zh string }{
	{"themeMode", "Theme", "主题"},
	{"appIcon", "App Icon", "应用图标"},
	{"locale", "Locale", "语言"},
	{"editorSoftWrap", "Word Wrap", "自动换行"},
	{"editorTabSize", "Tab Size", "制表符宽度"},
	{"editorFontSize", "Editor Font Size", "编辑器字体大小"},
	{"uiFontSize", "UI Font Size", "界面字体大小"},
	{"uiDensity", "UI Density", "界面密度"},
	{"sidebarHidden", "Sidebar", "侧边栏"},
	{"editorFontFamily", "Editor Font Family", "编辑器字体"},
	{"editorFontWeight", "Editor Font Weight", "编辑器字重"},
	{"editorLineHeight", "Editor Line Height", "编辑器行高"},
	{"editorFontFeatures", "Editor Font Features", "编辑器字体特性"},
	{"columnGuides", "Column Guides", "列参考线"},
	{"previewMermaid", "Mermaid Preview", "Mermaid 预览"},
	{"formatOnSave", "Format on Save", "保存时格式化"},
	{"organizeImportsOnSave", "Organize Imports on Save", "保存时整理导入"},
	{"fixAllOnSave", "Fix All on Save", "保存时全部修复"},
	{"autoSave", "Auto Save", "自动保存"},
	{"scmAllBranches", "All Branches (SCM)", "全部分支（SCM）"},
	{"confirmBeforeQuit", "Confirm Before Quit", "退出前确认"},
	{"restoreLastProject", "Restore Last Project", "恢复上次项目"},
	{zoomRowKey, "Window: Zoom", "窗口：缩放"},
	{kbRowKey, "Keyboard Shortcuts", "键盘快捷键"},
}

func TestSettingsRowTitlesEnglishVerbatim(t *testing.T) {
	if len(settingsRowTitleCases) != 24 {
		t.Fatalf("settings row title cases = %d, want 24", len(settingsRowTitleCases))
	}
	seen := map[string]bool{}
	for _, tc := range settingsRowTitleCases {
		seen[tc.key] = true
		if got := settingsRowTitle(tc.key); got != tc.en {
			t.Errorf("%s en title = %q, want old literal %q", tc.key, got, tc.en)
		}
		if got := settingsRowEnglishTitle(tc.key); got != tc.en {
			t.Errorf("%s english title = %q, want %q", tc.key, got, tc.en)
		}
	}
	for _, f := range settingsSchema {
		if !seen[f.Key] {
			t.Errorf("schema key %q has no settings row title case", f.Key)
		}
	}
	for _, k := range []string{zoomRowKey, kbRowKey} {
		if !seen[k] {
			t.Errorf("synthetic row %q has no settings row title case", k)
		}
	}
	if got := settingsRowTitle("bogusKey"); got != "Bogus key" {
		t.Errorf("unknown key title = %q, want humanized Bogus key", got)
	}
}

func TestSettingsRowTitlesZhHansAndFallback(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	byKey := map[string]settingsRow{}
	for _, r := range a.allSettingsRows() {
		byKey[r.Key()] = r
	}
	if len(byKey) != 24 {
		t.Fatalf("allSettingsRows = %d rows, want 24", len(byKey))
	}
	for _, tc := range settingsRowTitleCases {
		if got := settingsRowTitle(tc.key); got != tc.zh {
			t.Errorf("%s zh title = %q, want %q", tc.key, got, tc.zh)
		}
		if got := byKey[tc.key].Title; got != tc.zh {
			t.Errorf("row %s title = %q, want zh %q", tc.key, got, tc.zh)
		}
		catKey := "settings_row_" + tc.key
		if got := locales.Catalog.Format("en", catKey, nil); got != tc.en {
			t.Errorf("%s catalog en = %q, want %q", catKey, got, tc.en)
		}
		if got := locales.Catalog.Format("zh-Hans", catKey, nil); got != tc.zh {
			t.Errorf("%s catalog zh = %q, want %q", catKey, got, tc.zh)
		}
		if tc.zh == "" || tc.zh == tc.en {
			t.Errorf("%s zh = %q, want non-empty distinct from en %q", tc.key, tc.zh, tc.en)
		}
		for _, unk := range []string{"fr", "xx-YY"} {
			if got := locales.Catalog.Format(unk, catKey, nil); got != tc.en {
				t.Errorf("%s unknown locale %s = %q, want en fallback %q", catKey, unk, got, tc.en)
			}
		}
	}
}

func TestSettingsRowSearchMatchesBothLocales(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	row := settingsRow{
		Field: settingsField{Key: "editorSoftWrap", Category: settingsCategoryEditor, Hint: "zzz"},
		Title: "自动换行",
	}
	for _, q := range []string{"word", "自动换行", "自动换行 word", "编辑器", "editor"} {
		if !settingsRowMatches(row, matchWords(q)) {
			t.Errorf("zh row should match query %q via localized or English title/category", q)
		}
	}
	if settingsRowMatches(row, matchWords("自动换行 nonexistentqq")) {
		t.Error("row should not match a query with an absent word")
	}
}
