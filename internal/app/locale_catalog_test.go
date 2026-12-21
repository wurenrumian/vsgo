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
	if len(en) != 1127 || len(zh) != 1127 {
		t.Fatalf("catalog sizes en=%d zh=%d, want 1127 incl @@locale (1126 messages)", len(en), len(zh))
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
	"workbench.action.quickOpen":                        {"Quick Open File…", "快速打开文件…"},
	"workbench.action.files.openFolder":                 {"Open Folder…", "打开文件夹…"},
	"workbench.action.findInFiles":                      {"Find in Files", "在文件中查找"},
	"git.fetch":                                         {"Git: Fetch From All Remotes", "Git：从所有远程仓库获取"},
	"git.push":                                          {"Git: Push", "Git：推送"},
	"workbench.view.explorer":                           {"View: Show Explorer", "查看：显示资源管理器"},
	"workbench.view.scm":                                {"View: Show Source Control", "查看：显示源代码管理"},
	"workbench.action.openCrashLogFolder":               {"Help: Open Crash Log Folder", "帮助：打开崩溃日志文件夹"},
	"help.checkForUpdates":                              {"Help: Check for Updates…", "帮助：检查更新…"},
	"workbench.action.openSettings":                     {"Preferences: Open Settings", "首选项：打开设置"},
	"workbench.action.remote.disconnect":                {"Remote: Disconnect from SSH Host", "远程：断开 SSH 主机连接"},
	"editor.action.formatDocument":                      {"Format Document", "格式化文档"},
	"workbench.action.files.saveAll":                    {"Save All", "保存全部"},
	"workbench.action.toggleProblemsPanel":              {"View: Show Problems", "查看：显示问题面板"},
	"workbench.action.files.saveAs":                     {"Save As…", "另存为…"},
	"workbench.action.activateProject2":                 {"Project: Open Shortcut 2", "项目：打开第 2 个快捷方式"},
	"workbench.action.activateTab2":                     {"View: Open Tab 2", "视图：打开第 2 个标签"},
	"workbench.action.files.copyPath":                   {"Copy Path of Active File", "复制活动文件的路径"},
	"workbench.action.files.copyRelativePath":           {"Copy Relative Path of Active File", "复制活动文件的相对路径"},
	"editor.action.nextMarker":                          {"Go to Next Diagnostic", "转到下一个诊断"},
	"editor.action.prevMarker":                          {"Go to Previous Diagnostic", "转到上一个诊断"},
	"workbench.action.revealInOSFileManager":            {"Reveal Active File in OS File Manager", "在系统文件管理器中显示活动文件"},
	"workbench.action.moveEditorToPreviousGroup":        {"Move Editor to Previous Group", "将编辑器移动到上一个组"},
	"workbench.action.toggleFullScreen":                 {"Toggle Full Screen", "切换全屏"},
	"workbench.action.splitEditorLeft":                  {"Split Editor Left", "向左拆分编辑器"},
	"workbench.action.splitEditorUp":                    {"Split Editor Up", "向上拆分编辑器"},
	"workbench.action.moveTabLeftInGroup":               {"Move Tab Left in Group", "在组内左移标签页"},
	"workbench.action.moveTabRightInGroup":              {"Move Tab Right in Group", "在组内右移标签页"},
	"workbench.action.activateLastTabInGroup":           {"View: Open Last Tab", "视图：打开最后一个标签"},
	"git.stageActiveFile":                               {"Git: Stage Active File", "Git：暂存活动文件"},
	"git.unstageActiveFile":                             {"Git: Unstage Active File", "Git：取消暂存活动文件"},
	"git.stageAll":                                      {"Git: Stage All Changes", "Git：暂存全部更改"},
	"git.unstageAll":                                    {"Git: Unstage All Changes", "Git：取消暂存全部更改"},
	"git.commit":                                        {"Git: Commit", "Git：提交"},
	"git.openGraph":                                     {"Git: Open Graph", "Git：打开提交图"},
	"editor.action.sortLinesAscending":                  {"Sort Lines Ascending", "按升序排列行"},
	"editor.action.transformToSnakecase":                {"Transform to Snake Case", "转换为蛇形命名"},
	"editor.action.trimTrailingWhitespace":              {"Trim Trailing Whitespace", "裁剪尾随空格"},
	"editor.action.insertCursorAtEndOfEachLineSelected": {"Add Cursors to Line Ends", "在行尾添加光标"},
	"workbench.action.files.openFile":                   {"Open File…", "打开文件…"},
	"editor.action.quickFix":                            {"Quick Fix…", "快速修复…"},
	"editor.action.formatSelection":                     {"Format Selection", "格式化选区"},
	"workbench.action.showAllSymbols":                   {"Go to Symbol in Workspace…", "转到工作区中的符号…"},
	"editor.action.showHover":                           {"Show Hover", "显示悬停提示"},
}

func TestCommandTitlesEnglishVerbatim(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	cmds := a.commandList()
	if len(cmds) != 158 {
		t.Fatalf("command count = %d, want 158", len(cmds))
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
	{"uiFontFamily", "Interface Font", "界面字体"},
	{"uiDensity", "UI Density", "界面密度"},
	{"sidebarHidden", "Sidebar", "侧边栏"},
	{"editorFontFamily", "Editor Font Family", "编辑器字体"},
	{"editorFontWeight", "Editor Font Weight", "编辑器字重"},
	{"editorLineHeight", "Editor Line Height", "编辑器行高"},
	{"editorFontFeatures", "Editor Font Features", "编辑器字体特性"},
	{"columnGuides", "Column Guides", "列参考线"},
	{"previewMermaid", "Mermaid Preview", "Mermaid 预览"},
	{"markdownPreviewMode", "Markdown Preview Mode", "Markdown 预览模式"},
	{"searchOpenMode", "Search Result Open Mode", "搜索结果打开方式"},
	{"editorStickyScroll", "Sticky Scroll", "吸顶滚动"},
	{"editorStickyScrollDepth", "Sticky Scroll Depth", "吸顶滚动层数"},
	{"editorMinimap", "Editor Minimap", "编辑器微型地图"},
	{"formatOnSave", "Format on Save", "保存时格式化"},
	{"organizeImportsOnSave", "Organize Imports on Save", "保存时整理导入"},
	{"fixAllOnSave", "Fix All on Save", "保存时全部修复"},
	{"autoSave", "Auto Save", "自动保存"},
	{"scmAllBranches", "All Branches (SCM)", "全部分支（SCM）"},
	{"confirmBeforeQuit", "Confirm Before Quit", "退出前确认"},
	{"restoreLastProject", "Restore Last Project", "恢复上次项目"},
	{"explorerAutoReveal", "Explorer: Auto Reveal", "资源管理器：自动定位当前文件"},
	{zoomRowKey, "Window: Zoom", "窗口：缩放"},
	{kbRowKey, "Keyboard Shortcuts", "键盘快捷键"},
	{"updatesAutoCheck", "Check for Updates Automatically", "自动检查更新"},
	{"updatesAutoDownload", "Download Updates Automatically", "自动下载更新"},
	{updateLastCheckedRowKey, "Last Checked", "上次检查"},
	{updateCheckNowRowKey, "Check for Updates", "检查更新"},
	{"searchHistory", "Clear Search History", "清除搜索历史"},
}

func TestSettingsRowTitlesEnglishVerbatim(t *testing.T) {
	if len(settingsRowTitleCases) != 36 {
		t.Fatalf("settings row title cases = %d, want 36", len(settingsRowTitleCases))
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
	for _, k := range []string{zoomRowKey, kbRowKey, updateLastCheckedRowKey, updateCheckNowRowKey} {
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
	if len(byKey) != 36 {
		t.Fatalf("allSettingsRows = %d rows, want 36", len(byKey))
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
		Field: settingsField{Key: "editorSoftWrap", Category: settingsCategoryEditor},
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

var settingsRowHintCases = []struct{ key, en, zh string }{
	{"themeMode", "Color theme.", "界面配色主题。"},
	{"appIcon", "Window and taskbar icon.", "窗口与任务栏图标。"},
	{"locale", "Interface language.", "界面语言。"},
	{"editorSoftWrap", "Wrap long lines to fit the editor width.", "按编辑区宽度对长行自动换行。"},
	{"editorTabSize", "Spaces per tab stop (1–32).", "制表符宽度（1–32 个空格）。"},
	{"editorFontSize", "Code font size (9–24).", "代码字号（9–24）。"},
	{"uiFontSize", "Interface font size (11–16).", "界面字号（11–16）。"},
	{"uiFontFamily", "Font family for menus, tabs and sidebars.", "菜单、标签与侧边栏使用的界面字体。"},
	{"uiDensity", "Row spacing in sidebars and lists.", "侧边栏与列表的行距密度。"},
	{"sidebarHidden", "Show or hide the primary sidebar.", "显示或隐藏主侧边栏。"},
	{"editorFontFamily", "Monospace font family for code; fallbacks apply in order.", "代码区使用的等宽字体，后备字体按顺序生效。"},
	{"editorFontWeight", "Code font weight (default 400).", "代码字重（默认 400）。"},
	{"editorLineHeight", "Code line height multiplier (default 1.5).", "代码行高倍数（默认 1.5）。"},
	{"editorFontFeatures", "OpenType font features, e.g. calt=0, liga=0.", "OpenType 字体特性，例如 calt=0, liga=0。"},
	{"columnGuides", "Vertical rulers at column positions, e.g. 80, 100.", "在指定列显示垂直参考线，例如 80, 100。"},
	{"previewMermaid", "Render Mermaid diagrams in Markdown preview.", "在 Markdown 预览中渲染 Mermaid 图表。"},
	{"markdownPreviewMode", "Where the Markdown preview button opens.", "点击 Markdown 预览按钮时的打开方式。"},
	{"searchOpenMode", "Where clicking a search result opens the file.", "点击搜索结果时的文件打开位置。"},
	{"editorStickyScroll", "Keep enclosing scope headers pinned while scrolling.", "滚动时在顶部固定当前作用域标题行。"},
	{"editorStickyScrollDepth", "Maximum pinned scope levels (1–3).", "最多固定的作用域层数（1–3）。"},
	{"editorMinimap", "Show a code overview on the right edge.", "在编辑区右侧显示代码缩略图。"},
	{"formatOnSave", "Format the document when saving.", "保存文件时自动格式化文档。"},
	{"organizeImportsOnSave", "Organize imports when saving.", "保存文件时自动整理导入。"},
	{"fixAllOnSave", "Apply auto-fixes when saving.", "保存文件时自动应用全部修复。"},
	{"autoSave", "Save automatically after a pause or focus change.", "短暂停顿或切换焦点时自动保存。"},
	{"scmAllBranches", "Include commits from all branches and tags in history.", "提交历史包含所有分支和标签。"},
	{"confirmBeforeQuit", "Ask for confirmation before quitting.", "退出应用前先确认。"},
	{"restoreLastProject", "Reopen the last project on startup.", "启动时重新打开上次项目。"},
	{"explorerAutoReveal", "Reveal and select the active file in the Explorer.", "切换标签时自动在资源管理器中定位当前文件。"},
	{kbRowKey, "View and customize keyboard shortcuts.", "查看和自定义键盘快捷键。"},
	{"updatesAutoCheck", "Check for new versions in the background.", "在后台自动检查新版本。"},
	{"updatesAutoDownload", "Download updates automatically for the next launch.", "自动下载更新并在下次启动时安装。"},
	{updateLastCheckedRowKey, "Time of the last update check.", "上次检查更新的时间。"},
	{updateCheckNowRowKey, "Check for a newer version now.", "立即检查新版本。"},
	{"searchHistory", "Clear saved search queries.", "清除已保存的搜索历史。"},
}

func TestSettingsRowHintsEnglishVerbatim(t *testing.T) {
	if len(settingsRowHintCases) != 35 {
		t.Fatalf("settings row hint cases = %d, want 35", len(settingsRowHintCases))
	}
	seen := map[string]bool{}
	for _, tc := range settingsRowHintCases {
		seen[tc.key] = true
		if got := settingsRowHint(tc.key); got != tc.en {
			t.Errorf("%s en hint = %q, want old literal %q", tc.key, got, tc.en)
		}
		if got := settingsRowEnglishHint(tc.key); got != tc.en {
			t.Errorf("%s english hint = %q, want %q", tc.key, got, tc.en)
		}
	}
	for _, f := range settingsSchema {
		if !seen[f.Key] {
			t.Errorf("schema key %q has no settings row hint case", f.Key)
		}
	}
	if got := locales.In("en").SettingsRowHintZoom("IN", "OUT", "RESET"); got != "Zoom level (IN / OUT, RESET to reset)." {
		t.Errorf("en zoom hint template = %q", got)
	}
}

func TestSettingsRowHintsZhHansAndFallback(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	byKey := map[string]settingsRow{}
	for _, r := range a.allSettingsRows() {
		byKey[r.Key()] = r
	}
	for _, tc := range settingsRowHintCases {
		if got := settingsRowHint(tc.key); got != tc.zh {
			t.Errorf("%s zh hint = %q, want %q", tc.key, got, tc.zh)
		}
		if got := byKey[tc.key].Hint(); got != tc.zh {
			t.Errorf("row %s hint = %q, want zh %q", tc.key, got, tc.zh)
		}
		if got := byKey[tc.key].EnglishHint(); got != tc.en {
			t.Errorf("row %s english hint = %q, want %q", tc.key, got, tc.en)
		}
		catKey := "settings_row_hint_" + tc.key
		if got := locales.Catalog.Format("en", catKey, nil); got != tc.en {
			t.Errorf("%s catalog en = %q, want %q", catKey, got, tc.en)
		}
		if got := locales.Catalog.Format("zh-Hans", catKey, nil); got != tc.zh {
			t.Errorf("%s catalog zh = %q, want %q", catKey, got, tc.zh)
		}
		if tc.zh == "" || tc.zh == tc.en {
			t.Errorf("%s zh = %q, want non-empty distinct from en %q", tc.key, tc.zh, tc.en)
		}
		if got := locales.Catalog.Format("fr", catKey, nil); got != tc.en {
			t.Errorf("%s unknown locale = %q, want en fallback %q", catKey, got, tc.en)
		}
	}
	if got := locales.In("zh-Hans").SettingsRowHintZoom("IN", "OUT", "RESET"); got != "缩放级别（IN / OUT，RESET 重置）。" {
		t.Errorf("zh zoom hint template = %q", got)
	}
	args := map[string]any{"zoomIn": "IN", "zoomOut": "OUT", "zoomReset": "RESET"}
	if got := locales.Catalog.Format("fr", "settings_row_hint_zoom", args); got != "Zoom level (IN / OUT, RESET to reset)." {
		t.Errorf("zoom hint unknown-locale fallback = %q", got)
	}
	zoom := byKey[zoomRowKey]
	if !strings.Contains(zoom.Hint(), "缩放级别") || !strings.Contains(zoom.EnglishHint(), "Zoom level (") {
		t.Errorf("zoom row hints zh=%q en=%q", zoom.Hint(), zoom.EnglishHint())
	}
}

func TestSettingsRowSearchMatchesHintsBothLocales(t *testing.T) {
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	byKey := map[string]settingsRow{}
	for _, r := range a.allSettingsRows() {
		byKey[r.Key()] = r
	}
	cases := []struct{ key, query string }{
		{"editorSoftWrap", "long lines"},
		{"editorSoftWrap", "对长行自动换行"},
		{"editorSoftWrap", "long 对长行"},
		{"themeMode", "color theme"},
		{"themeMode", "配色主题"},
		{"editorTabSize", "tab stop"},
		{"editorTabSize", "空格"},
	}
	for _, tc := range cases {
		if !settingsRowMatches(byKey[tc.key], matchWords(tc.query)) {
			t.Errorf("row %s should match hint query %q in either locale", tc.key, tc.query)
		}
	}
}

func TestSettingsRowButtonsAndLabelsLocale(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")
	cases := []struct {
		key, wantEn, wantZh string
		enFn, zhFn          func() string
	}{
		{"settings_reset", "Reset", "重置", en.SettingsReset, zh.SettingsReset},
		{"settings_inherit", "Inherit", "继承", en.SettingsInherit, zh.SettingsInherit},
		{"settings_reset_tooltip", "Restore the default", "恢复默认值", en.SettingsResetTooltip, zh.SettingsResetTooltip},
		{"settings_reset_zoom_tooltip", "Reset zoom to 100%", "重置缩放到 100%", en.SettingsResetZoomTooltip, zh.SettingsResetZoomTooltip},
		{"settings_inherit_tooltip", "Remove the folder value and inherit the user value", "删除文件夹值并继承用户值", en.SettingsInheritTooltip, zh.SettingsInheritTooltip},
		{"settings_overridden_by_folder", "Overridden by folder. ", "已被文件夹设置覆盖。 ", en.SettingsOverriddenByFolder, zh.SettingsOverriddenByFolder},
		{"settings_folder_badge", "folder", "文件夹", en.SettingsFolderBadge, zh.SettingsFolderBadge},
		{"settings_overridden_tooltip", "Overridden by this folder's .vsgo/settings.json", "已被此文件夹的 .vsgo/settings.json 覆盖", en.SettingsOverriddenTooltip, zh.SettingsOverriddenTooltip},
		{"settings_on", "On", "开", en.SettingsOn, zh.SettingsOn},
		{"settings_off", "Off", "关", en.SettingsOff, zh.SettingsOff},
		{"settings_visible", "Visible", "可见", en.SettingsVisible, zh.SettingsVisible},
		{"settings_hidden", "Hidden", "已隐藏", en.SettingsHidden, zh.SettingsHidden},
		{"settings_default", "Default", "默认", en.SettingsDefault, zh.SettingsDefault},
		{"settings_font_family_default", "System monospace", "默认等宽字体", en.SettingsFontFamilyDefault, zh.SettingsFontFamilyDefault},
		{"settings_enum_system_default", "System default", "系统默认", en.SettingsEnumSystemDefault, zh.SettingsEnumSystemDefault},
	}
	for _, tc := range cases {
		if got := tc.enFn(); got != tc.wantEn {
			t.Errorf("%s en = %q, want old literal %q", tc.key, got, tc.wantEn)
		}
		if got := tc.zhFn(); got != tc.wantZh {
			t.Errorf("%s zh = %q, want %q", tc.key, got, tc.wantZh)
		}
		if got := locales.Catalog.Format("fr", tc.key, nil); got != tc.wantEn {
			t.Errorf("%s unknown locale = %q, want en fallback %q", tc.key, got, tc.wantEn)
		}
	}
	a := New()
	closeAppOnCleanup(t, a)
	tt := ui.NewTester(a.View, 1200, 800)
	defer tt.SetLocale("")
	if onOffLabel(true) != "On" || onOffLabel(false) != "Off" || visibleLabel(true) != "Visible" || visibleLabel(false) != "Hidden" {
		t.Errorf("en status labels = %q/%q/%q/%q", onOffLabel(true), onOffLabel(false), visibleLabel(true), visibleLabel(false))
	}
	if fontDefaultLabel() != "System monospace" {
		t.Errorf("en font default label = %q", fontDefaultLabel())
	}
	tt.SetLocale("zh-Hans")
	if onOffLabel(true) != "开" || onOffLabel(false) != "关" || visibleLabel(true) != "可见" || visibleLabel(false) != "已隐藏" {
		t.Errorf("zh status labels = %q/%q/%q/%q", onOffLabel(true), onOffLabel(false), visibleLabel(true), visibleLabel(false))
	}
	if fontDefaultLabel() != "默认等宽字体" {
		t.Errorf("zh font default label = %q", fontDefaultLabel())
	}
	if !isFontDefaultLabel("System monospace") || !isFontDefaultLabel("默认等宽字体") || isFontDefaultLabel("Consolas") {
		t.Error("isFontDefaultLabel should accept both locales' default labels only")
	}
}

func TestSettingsRowResetButtonZhHans(t *testing.T) {
	_, tt, p, _ := openPanelProjectApp(t, "")
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	panelOpen(t, tt)
	panelClick(t, tt, "编辑器 category")
	if !tt.HasText("制表符宽度") {
		t.Fatalf("zh Tab Size row missing; texts=%q", tt.Texts())
	}
	if tt.HasText("重置") {
		t.Fatalf("reset button shown for unmodified Tab Size; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "制表符宽度 increase")
	if !pollUntil(tt, func() bool { return loadSettings(p).EditorTabSize == 5 }) {
		t.Fatalf("tab size after increase = %d, want 5", loadSettings(p).EditorTabSize)
	}
	if !tt.HasText("重置") {
		t.Fatalf("zh reset button missing after modifying Tab Size; texts=%q", tt.Texts())
	}
	panelClick(t, tt, "制表符宽度 reset")
	if !pollUntil(tt, func() bool { return loadSettings(p).EditorTabSize == 0 }) {
		t.Fatalf("tab size after zh reset click = %d, want 0 (default)", loadSettings(p).EditorTabSize)
	}
}
