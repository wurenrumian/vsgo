// Package langid maps file extensions to LSP language IDs without
// depending on the LSP client or buffers packages.
package langid

import (
	"path"
	"strings"
)

var extToLangID = map[string]string{
	".go": "go",

	".py": "python", ".pyi": "python",

	".ts": "typescript", ".tsx": "typescriptreact", ".mts": "typescript", ".cts": "typescript",
	".js": "javascript", ".jsx": "javascriptreact",
	".mjs": "javascript", ".cjs": "javascript",

	".c": "c", ".h": "c",
	".cpp": "cpp", ".cc": "cpp", ".cxx": "cpp", ".c++": "cpp", ".ixx": "cpp",
	".hpp": "cpp", ".hh": "cpp", ".hxx": "cpp", ".h++": "cpp",
	".tpp": "cpp", ".ipp": "cpp", ".inl": "cpp", ".txx": "cpp",
	".cu": "cpp", ".cuh": "cpp",

	".cs": "csharp",

	".java": "java",
}

// ForPath maps a file path to a languageID, or "" if unserved.
func ForPath(relPath string) string {
	return extToLangID[strings.ToLower(path.Ext(relPath))]
}
