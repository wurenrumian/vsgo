package lsp

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"time"
)

// CUDA sources: clang recognizes .cu as CUDA by extension, but treats
// .cuh as an unknown linker input (fe_expected_compiler_job). Overlay a
// compile command with `-x cuda` and the host CUDA path for both,
// preserving flags from a compilation database or compile_flags.txt.
func (m *Manager) prepareClangdDoc(srv *server, td *trackedDoc) error {
	if srv == nil || srv.spec.Name != "clangd" || td == nil || m.t == nil {
		return nil
	}
	uri := td.src.URI()
	rel, ok := m.t.URIToRel(uri)
	if !ok {
		return nil
	}
	ext := strings.ToLower(path.Ext(rel))
	if ext != ".cu" && ext != ".cuh" {
		return nil
	}
	abs, ok := m.t.AbsFromURI(uri)
	if !ok {
		abs = m.t.RelToAbs(rel)
	}
	srv.cfgMu.Lock()
	if srv.overlaid[abs] {
		srv.cfgMu.Unlock()
		return nil
	}
	srv.cfgMu.Unlock()

	root := srv.rootRel
	if root == "" {
		root = "."
	}
	cmd, wd, need := m.clangdCUDACommand(root, rel, abs)
	if need {
		if err := srv.client.Notify("workspace/didChangeConfiguration", map[string]any{
			"settings": map[string]any{
				"compilationDatabaseChanges": map[string]any{
					abs: map[string]any{
						"workingDirectory":   wd,
						"compilationCommand": cmd,
					},
				},
			},
		}); err != nil {
			return err
		}
	}
	srv.cfgMu.Lock()
	if srv.overlaid == nil {
		srv.overlaid = map[string]bool{}
	}
	srv.overlaid[abs] = true
	srv.cfgMu.Unlock()
	return nil
}

func (m *Manager) clangdCUDACommand(rootRel, rel, abs string) (argv []string, wd string, need bool) {
	wd = m.t.RelToAbs(path.Dir(rel))
	entries, ok := m.readCompileCommands(rootRel)
	if ok {
		for _, e := range entries {
			args := e.args()
			dir := e.Directory
			if dir == "" {
				dir = hostDir(abs)
			}
			idx := findTargetIndex(args, dir, abs)
			if len(args) == 0 || idx < 0 {
				continue
			}
			if hasCUDAFlag(args) {
				return nil, dir, false
			}
			args = insertArgs(args, idx, "-x", "cuda")
			return args, dir, true
		}
	}
	var args []string
	args = append(args, "clang", "-x", "cuda")
	if cuda := m.cudaPath(); cuda != "" {
		args = append(args, "--cuda-path="+cuda)
	}
	if !ok {
		args = append(args, m.readCompileFlags(rootRel)...)
	}
	args = append(args, "--", abs)
	return args, wd, true
}

type compileCommandEntry struct {
	Directory string   `json:"directory"`
	File      string   `json:"file"`
	Arguments []string `json:"arguments"`
	Command   string   `json:"command"`
}

func (e compileCommandEntry) args() []string {
	if len(e.Arguments) > 0 {
		return append([]string(nil), e.Arguments...)
	}
	if strings.TrimSpace(e.Command) != "" {
		return splitShellWords(e.Command)
	}
	return nil
}

func (m *Manager) readCompileCommands(rootRel string) ([]compileCommandEntry, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rel := "compile_commands.json"
	if rootRel != "" && rootRel != "." {
		rel = rootRel + "/compile_commands.json"
	}
	data, err := m.t.Read(ctx, rel)
	if err != nil {
		return nil, false
	}
	var entries []compileCommandEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, false
	}
	return entries, true
}

func (m *Manager) readCompileFlags(rootRel string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rel := "compile_flags.txt"
	if rootRel != "" && rootRel != "." {
		rel = rootRel + "/compile_flags.txt"
	}
	data, err := m.t.Read(ctx, rel)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func (m *Manager) cudaPath() string {
	env, ok := m.t.(interface{ Env(string) string })
	if !ok {
		return ""
	}
	for _, key := range []string{"CUDA_PATH", "CUDA_HOME", "CUDA_ROOT"} {
		if p := strings.Trim(strings.TrimSpace(env.Env(key)), `"`); p != "" {
			return p
		}
	}
	return ""
}

func hasCUDAFlag(args []string) bool {
	for i, a := range args {
		if a == "-xcuda" || a == "--cuda" {
			return true
		}
		if a == "-x" && i+1 < len(args) && strings.HasPrefix(args[i+1], "cuda") {
			return true
		}
	}
	return false
}

func findTargetIndex(args []string, dir, abs string) int {
	for i := len(args) - 1; i >= 1; i-- {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			continue
		}
		candidate := a
		if !isHostAbs(a) {
			candidate = joinHostPath(dir, a)
		}
		if sameHostPath(candidate, abs) {
			return i
		}
	}
	return -1
}

func hostDir(p string) string {
	i := strings.LastIndexAny(p, `/\`)
	if i <= 0 {
		if i == 0 {
			return p[:1]
		}
		return "."
	}
	return p[:i]
}

func insertArgs(args []string, idx int, extra ...string) []string {
	if idx < 0 {
		idx = 0
	}
	if idx > len(args) {
		idx = len(args)
	}
	out := make([]string, 0, len(args)+len(extra))
	out = append(out, args[:idx]...)
	out = append(out, extra...)
	out = append(out, args[idx:]...)
	return out
}

func isHostAbs(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func joinHostPath(dir, p string) string {
	if dir == "" {
		return p
	}
	sep := "/"
	if strings.Contains(dir, "\\") && !strings.Contains(dir, "/") {
		sep = "\\"
	}
	dir = strings.TrimRight(dir, "/\\")
	p = strings.TrimLeft(strings.ReplaceAll(p, "\\", "/"), "/")
	if sep == "\\" {
		p = strings.ReplaceAll(p, "/", "\\")
	}
	return dir + sep + p
}

func normalizeHostPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean(p)
	return p
}

func sameHostPath(a, b string) bool {
	na, nb := normalizeHostPath(a), normalizeHostPath(b)
	if strings.HasPrefix(na, "/") && strings.HasPrefix(nb, "/") {
		return na == nb
	}
	return strings.EqualFold(na, nb)
}

// splitShellWords splits a compile_commands "command" string with minimal
// POSIX quoting while preserving Windows path backslashes.
func splitShellWords(s string) []string {
	var out []string
	var cur strings.Builder
	inWord, quote := false, byte(0)
	flush := func() {
		if inWord {
			out = append(out, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if quote == '"' {
			if c == '"' {
				quote = 0
			} else if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			flush()
		case '\'', '"':
			quote = c
			inWord = true
		case '\\':
			if i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t' || s[i+1] == '"' || s[i+1] == '\'' || s[i+1] == '\\') {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(c)
			}
			inWord = true
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	flush()
	return out
}
