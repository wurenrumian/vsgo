package locales

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"
)

var placeholderRe = regexp.MustCompile(`\{([a-zA-Z0-9_]+)(?:,[^}]*)?\}`)

func extractPlaceholders(s string) []string {
	matches := placeholderRe.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func loadCatalogFile(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return m
}

func TestCatalogKeyAndPlaceholderParity(t *testing.T) {
	en := loadCatalogFile(t, "en.json")
	zh := loadCatalogFile(t, "zh-Hans.json")
	if en["@@locale"] != "en" || zh["@@locale"] != "zh-Hans" {
		t.Fatalf("unexpected @@locale: en=%q zh=%q", en["@@locale"], zh["@@locale"])
	}
	for k, ev := range en {
		zv, ok := zh[k]
		if !ok {
			t.Errorf("zh-Hans.json missing key %q", k)
			continue
		}
		if k == "@@locale" {
			continue
		}
		if ev == "" {
			t.Errorf("en.json key %q is empty", k)
		}
		if zv == "" {
			t.Errorf("zh-Hans.json key %q is empty", k)
		}
		ep := extractPlaceholders(ev)
		zp := extractPlaceholders(zv)
		if !slices.Equal(ep, zp) {
			t.Errorf("key %q placeholder mismatch: en=%v zh=%v", k, ep, zp)
		}
	}
	for k := range zh {
		if _, ok := en[k]; !ok {
			t.Errorf("en.json missing key %q", k)
		}
	}
}
