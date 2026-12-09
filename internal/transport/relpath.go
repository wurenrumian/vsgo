package transport

import (
	"fmt"
	"path"
	"strings"
)

// cleanRel validates and normalizes a slash-separated relative path.
// Absolute paths and paths escaping the root are rejected.
func cleanRel(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "//") {
		return "", fmt.Errorf("transport: %q is not a relative path", rel)
	}
	if len(rel) >= 2 && rel[1] == ':' {
		return "", fmt.Errorf("transport: %q is not a relative path", rel)
	}
	cleaned := path.Clean(rel)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("transport: %q escapes the project root", rel)
	}
	return cleaned, nil
}
