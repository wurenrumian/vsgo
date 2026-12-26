package lsp

import (
	"context"
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"time"
)

// prepareClangdDoc injects a fallback `-x cuda` compile overlay only when
// clangd lacks project-level CUDA compilation context (such as a standalone
// .cuh header without a compilation database, which clang otherwise rejects
// with fe_expected_compiler_job). When .clangd or compile_commands.json
// already describes the project, clangd's own database and interpolation win.
func (m *Manager) prepareClangdDoc(srv *server, td *trackedDoc) error {
	if srv == nil || srv.spec.Name != "clangd" || td == nil || m.t == nil {
		return nil
	}
	uri := td.docURI()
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
	cmd, wd, need := m.clangdCUDACommandFor(srv, root, rel, abs)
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

const clangdConfigCacheTTL = 10 * time.Second

type cachedClangdCfg struct {
	cfg clangdConfig
	at  time.Time
}

func (s *server) invalidateClangdCache() {
	s.cfgMu.Lock()
	s.clangdCfgBy = nil
	s.clangdCDB = nil
	s.clangdHasCDB = false
	s.clangdCDBAt = time.Time{}
	s.cfgMu.Unlock()
}

type clangdConfig struct {
	found       bool
	cdbDirRel   string
	cdbDisabled bool
	hasCUDA     bool
}

func (m *Manager) clangdCUDACommand(rootRel, rel, abs string) (argv []string, wd string, need bool) {
	return m.clangdCUDACommandFor(nil, rootRel, rel, abs)
}

func (m *Manager) clangdCUDACommandFor(srv *server, rootRel, rel, abs string) (argv []string, wd string, need bool) {
	ext := strings.ToLower(path.Ext(rel))
	wd = m.t.RelToAbs(path.Dir(rel))
	cfg := m.readClangdConfigCached(srv, rel)
	entries, hasCDB := m.findCompileCommandsCached(srv, rootRel, cfg)
	if hasCDB {
		for _, e := range entries {
			dir := e.Directory
			if dir == "" {
				dir = hostDir(abs)
			}
			if e.File != "" {
				candidate := e.File
				if !isHostAbs(candidate) {
					candidate = joinHostPath(dir, candidate)
				}
				if !sameHostPath(candidate, abs) {
					continue
				}
			}
			args := e.args()
			idx := findTargetIndex(args, dir, abs)
			if len(args) == 0 || idx < 0 {
				continue
			}
			if ext == ".cu" || hasCUDAFlag(args) {
				return nil, dir, false
			}
			args = insertArgs(args, idx, "-x", "cuda")
			return args, dir, true
		}
		if ext == ".cu" {
			return nil, wd, false
		}
		// Let clangd interpolate .cuh flags from an existing CUDA entry in the CDB.
		if cdbHasCUDAEntry(entries) {
			return nil, wd, false
		}
	}

	if ext == ".cu" {
		if cfg.found {
			return nil, wd, false
		}
		cuda := m.cudaPath()
		flags := m.readCompileFlags(rootRel)
		if cuda == "" && len(flags) == 0 {
			return nil, wd, false
		}
		args := []string{"clang", "-x", "cuda"}
		if cuda != "" {
			args = append(args, "--cuda-path="+cuda)
		}
		args = append(args, flags...)
		args = append(args, "--", abs)
		return args, wd, true
	}

	if cfg.hasCUDA {
		return nil, wd, false
	}
	args := []string{"clang", "-x", "cuda"}
	if cuda := m.cudaPath(); cuda != "" {
		args = append(args, "--cuda-path="+cuda)
	}
	if !hasCDB {
		args = append(args, m.readCompileFlags(rootRel)...)
	}
	args = append(args, "--", abs)
	return args, wd, true
}

func (m *Manager) readClangdConfigCached(srv *server, rel string) clangdConfig {
	dir := path.Dir(rel)
	if dir == "" {
		dir = "."
	}
	if srv != nil {
		srv.cfgMu.Lock()
		if c, ok := srv.clangdCfgBy[dir]; ok && time.Since(c.at) < clangdConfigCacheTTL {
			srv.cfgMu.Unlock()
			return c.cfg
		}
		srv.cfgMu.Unlock()
	}
	cfg := m.readClangdConfig(rel)
	if srv != nil {
		srv.cfgMu.Lock()
		if srv.clangdCfgBy == nil {
			srv.clangdCfgBy = map[string]cachedClangdCfg{}
		}
		srv.clangdCfgBy[dir] = cachedClangdCfg{cfg: cfg, at: time.Now()}
		srv.cfgMu.Unlock()
	}
	return cfg
}

func (m *Manager) findCompileCommandsCached(srv *server, rootRel string, cfg clangdConfig) ([]compileCommandEntry, bool) {
	if cfg.cdbDisabled {
		return nil, false
	}
	if srv != nil {
		srv.cfgMu.Lock()
		if !srv.clangdCDBAt.IsZero() && time.Since(srv.clangdCDBAt) < clangdConfigCacheTTL {
			entries, has := srv.clangdCDB, srv.clangdHasCDB
			srv.cfgMu.Unlock()
			return entries, has
		}
		srv.cfgMu.Unlock()
	}
	entries, has := m.findCompileCommands(rootRel, cfg)
	if srv != nil {
		srv.cfgMu.Lock()
		srv.clangdCDB = entries
		srv.clangdHasCDB = has
		srv.clangdCDBAt = time.Now()
		srv.cfgMu.Unlock()
	}
	return entries, has
}

func (m *Manager) readClangdConfig(rel string) clangdConfig {
	var cfg clangdConfig
	dir := path.Dir(rel)
	if dir == "" {
		dir = "."
	}
	parent := m.lifeContext()
	for {
		if parent.Err() != nil {
			break
		}
		p := ".clangd"
		if dir != "." {
			p = dir + "/.clangd"
		}
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		data, err := m.t.Read(ctx, p)
		cancel()
		if err == nil {
			cfg.found = true
			parseClangdYAML(string(data), dir, &cfg)
		}
		if dir == "." || dir == "/" {
			break
		}
		dir = path.Dir(dir)
	}
	return cfg
}

func parseClangdYAML(text, dirRel string, cfg *clangdConfig) {
	prevDashX := false
	for raw := range strings.SplitSeq(text, "\n") {
		if idx := strings.IndexByte(raw, '#'); idx >= 0 {
			raw = raw[:idx]
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if after, ok := strings.CutPrefix(line, "CompilationDatabase:"); ok {
			if cfg.cdbDirRel == "" && !cfg.cdbDisabled {
				val := strings.TrimSpace(after)
				val = strings.Trim(val, `"'`)
				switch strings.ToLower(val) {
				case "", "ancestors":
				case "none":
					cfg.cdbDisabled = true
				default:
					if !isHostAbs(val) {
						val = strings.ReplaceAll(val, "\\", "/")
						if dirRel != "" && dirRel != "." {
							val = path.Clean(dirRel + "/" + val)
						} else {
							val = path.Clean(val)
						}
						if !strings.HasPrefix(val, "..") {
							cfg.cdbDirRel = val
						}
					}
				}
			}
			prevDashX = false
			continue
		}
		item := strings.TrimSpace(strings.TrimPrefix(line, "-"))
		item = strings.Trim(item, `"'`)
		if item == "-xcuda" || item == "-xcu" || strings.HasPrefix(item, "-x cuda") || item == "-x cu" {
			cfg.hasCUDA = true
		}
		if prevDashX && (strings.HasPrefix(item, "cuda") || item == "cu") {
			cfg.hasCUDA = true
		}
		prevDashX = item == "-x"
	}
}

func (m *Manager) findCompileCommands(rootRel string, cfg clangdConfig) ([]compileCommandEntry, bool) {
	if cfg.cdbDisabled {
		return nil, false
	}
	seen := map[string]bool{}
	var candidates []string
	add := func(rel string) {
		rel = path.Clean(rel)
		if rel == "." || strings.HasPrefix(rel, "..") || seen[rel] {
			return
		}
		seen[rel] = true
		candidates = append(candidates, rel)
	}
	if cfg.cdbDirRel != "" {
		if cfg.cdbDirRel == "." {
			add("compile_commands.json")
		} else {
			add(cfg.cdbDirRel + "/compile_commands.json")
		}
	}
	if rootRel != "" && rootRel != "." {
		add(rootRel + "/compile_commands.json")
		add(rootRel + "/build/compile_commands.json")
	}
	add("compile_commands.json")
	add("build/compile_commands.json")
	parent := m.lifeContext()
	for _, rel := range candidates {
		if parent.Err() != nil {
			return nil, false
		}
		if entries, ok := m.readCompileCommandsRel(rel); ok {
			return entries, true
		}
	}
	return nil, false
}

const maxCompileCommandsBytes = 32 << 20 // 32 MiB cap to avoid OOM on huge CDBs

func (m *Manager) readCompileCommandsRel(rel string) ([]compileCommandEntry, bool) {
	ctx, cancel := context.WithTimeout(m.lifeContext(), 2*time.Second)
	defer cancel()
	if info, err := m.t.Stat(ctx, rel); err == nil && info.Size > maxCompileCommandsBytes {
		return nil, false
	}
	data, err := m.t.Read(ctx, rel)
	if err != nil || len(data) > maxCompileCommandsBytes {
		return nil, false
	}
	var entries []compileCommandEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, false
	}
	return entries, true
}

func cdbHasCUDAEntry(entries []compileCommandEntry) bool {
	for _, e := range entries {
		ext := strings.ToLower(path.Ext(strings.ReplaceAll(e.File, "\\", "/")))
		if ext == ".cu" || ext == ".cuh" {
			return true
		}
		if len(e.Arguments) == 0 && e.Command != "" && !strings.Contains(e.Command, "cuda") && !strings.Contains(e.Command, "nvcc") {
			continue
		}
		if hasCUDAFlag(e.args()) {
			return true
		}
	}
	return false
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

func (m *Manager) readCompileFlags(rootRel string) []string {
	ctx, cancel := context.WithTimeout(m.lifeContext(), 2*time.Second)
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
	for line := range strings.SplitSeq(string(data), "\n") {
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

const clangdProbeScript = `for c in clangd clangd-22 clangd-21 clangd-20 clangd-19 clangd-18 clangd-17 clangd-16 /usr/lib/llvm-*/bin/clangd; do
  p=$(command -v "$c" 2>/dev/null) || { [ -x "$c" ] && p="$c"; } || continue
  v=$("$p" --version 2>/dev/null | head -n 1)
  printf '%s\t%s\n' "$p" "$v"
done`

func (m *Manager) resetClangdProbe() {
	m.clangdProbeMu.Lock()
	m.clangdProbed = false
	m.clangdProbedCmd = ""
	m.clangdProbeMu.Unlock()
}

// resolveClangdCommand picks the newest clangd on POSIX hosts in a single
// shell round-trip (cached per Manager) so hosts whose default `clangd` is
// an old distro symlink (e.g. clangd-14) prefer installed newer LLVM versions.
// Concurrent callers share one probe and a transient probe failure is not
// cached, so the next call retries.
func (m *Manager) resolveClangdCommand() string {
	if m.t == nil || !strings.HasPrefix(m.t.RootAbs(), "/") {
		return ""
	}
	for {
		m.clangdProbeMu.Lock()
		if m.clangdProbed {
			cmd := m.clangdProbedCmd
			m.clangdProbeMu.Unlock()
			return cmd
		}
		if done := m.clangdProbeDone; done != nil {
			m.clangdProbeMu.Unlock()
			<-done
			continue
		}
		done := make(chan struct{})
		m.clangdProbeDone = done
		m.clangdProbeMu.Unlock()

		ctx, cancel := context.WithTimeout(m.lifeContext(), 2*time.Second)
		out, err := m.t.Run(ctx, ".", "sh", "-c", clangdProbeScript)
		cancel()
		best := ""
		if err == nil && len(out) > 0 {
			best = pickBestClangd(string(out))
		}

		m.clangdProbeMu.Lock()
		if err == nil {
			m.clangdProbed = true
			m.clangdProbedCmd = best
		}
		m.clangdProbeDone = nil
		close(done)
		m.clangdProbeMu.Unlock()
		return best
	}
}

func pickBestClangd(probeOut string) string {
	bestCmd := ""
	bestMajor := -1
	for line := range strings.SplitSeq(probeOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cmd, ver, _ := strings.Cut(line, "\t")
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			continue
		}
		major := parseClangdMajor(ver)
		if bestCmd == "" || major > bestMajor {
			bestCmd = cmd
			bestMajor = major
		}
	}
	return bestCmd
}

func parseClangdMajor(verLine string) int {
	lower := strings.ToLower(verLine)
	idx := strings.Index(lower, "version ")
	if idx < 0 {
		return -1
	}
	rest := strings.TrimSpace(verLine[idx+len("version "):])
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return -1
	}
	n, err := strconv.Atoi(rest[:end])
	if err != nil {
		return -1
	}
	return n
}

func hasCUDAFlag(args []string) bool {
	for i, a := range args {
		if a == "-xcuda" || a == "-xcu" || a == "--cuda" {
			return true
		}
		if a == "-x" && i+1 < len(args) && (strings.HasPrefix(args[i+1], "cuda") || args[i+1] == "cu") {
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
