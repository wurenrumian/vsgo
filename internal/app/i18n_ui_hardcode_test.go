package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"vsgo/internal/locales"
)

// UI copy belongs in internal/locales so every panel follows the app
// locale; brand names and symbols are the only permitted literals.
var hardcodedUITextRe = regexp.MustCompile(`(?:ui\.(?:Text|Button|PrimaryButton|SecondaryButton)|\.Tooltip|\.Placeholder)\(\s*"([^"]*)"`)

func TestUIPanelsUseLocaleCatalog(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if idx := strings.Index(line, "//"); idx >= 0 {
				line = line[:idx]
			}
			for _, m := range hardcodedUITextRe.FindAllStringSubmatch(line, -1) {
				text := m[1]
				if !strings.ContainsAny(text, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
					continue
				}
				if text == "vsgo" {
					continue
				}
				t.Errorf("%s:%d hardcoded UI text %q; add a locale key", f, i+1, text)
			}
		}
	}
}

func TestMainPanelWordingEnZh(t *testing.T) {
	en, zh := locales.In("en"), locales.In("zh-Hans")
	cases := []struct {
		name           string
		enGot, zhGot   string
		enWant, zhWant string
	}{
		{"git graph title", en.GitGraphTitle(), zh.GitGraphTitle(), "Git Graph", "Git 提交图"},
		{"git graph count", en.GitGraphCommitCount("3"), zh.GitGraphCommitCount("3"), "3 commits", "3 个提交"},
		{"ssh title", en.SshTitle(), zh.SshTitle(), "Connect to SSH host", "连接到 SSH 主机"},
		{"ssh fingerprint", en.SshFingerprint("ab"), zh.SshFingerprint("ab"), "Fingerprint: ab", "指纹：ab"},
		{"search no results", en.SearchNoResults(), zh.SearchNoResults(), "No results found", "未找到结果"},
		{"search results", en.SearchResultsManyFiles("5", "2"), zh.SearchResultsManyFiles("5", "2"), "5 results in 2 files", "5 个结果，位于 2 个文件"},
		{"errors copy all", en.ErrorsCopyAll(), zh.ErrorsCopyAll(), "Copy All", "全部复制"},
		{"welcome tagline", en.WelcomeTagline(), zh.WelcomeTagline(), "Open a folder to get started", "打开文件夹开始使用"},
		{"busy fetching", en.GitBusyFetching(), zh.GitBusyFetching(), "Fetching", "正在获取"},
	}
	for _, tc := range cases {
		if tc.enGot != tc.enWant {
			t.Errorf("%s en = %q, want %q", tc.name, tc.enGot, tc.enWant)
		}
		if tc.zhGot != tc.zhWant {
			t.Errorf("%s zh = %q, want %q", tc.name, tc.zhGot, tc.zhWant)
		}
	}
}
