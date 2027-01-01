package transport

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"vsgo/internal/procutil"
)

// WSLConfig describes one WSL distribution session.
type WSLConfig struct {
	Distro string // distribution name as printed by `wsl.exe -l -q`
	User   string // login user inside the distro; "" = distro default
	// Root: absolute POSIX path inside the distro; ""/"~" = login home.
	Root string
}

const (
	wslExeName   = "wsl.exe"
	wslLookLimit = 8 * time.Second
)

// WSL is one distribution as a Transport: Windows-side file IO through
// the distro's \\wsl.localhost share, process execution through wsl.exe.
// Absolute paths stay POSIX inside the distro so LSP/git see distro paths.
type WSL struct {
	cfg  WSLConfig
	root string // absolute POSIX path inside the distro
	unc  string // \\wsl.localhost\<distro>

	lookMu   sync.Mutex
	look     map[string]string // command -> resolved POSIX path ("" = missing)
	homeOnce sync.Once
	home     string
	closed   atomic.Bool
}

var errWSLClosed = fmt.Errorf("wsl: transport closed")

// ListWSLDistros returns the installed distributions, skipping the ones
// Docker manages for itself.
func ListWSLDistros(ctx context.Context) ([]string, error) {
	if runtime.GOOS != "windows" {
		return nil, fmt.Errorf("wsl: only available on Windows")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := procutil.NoWindow(exec.CommandContext(ctx, wslExeName, "-l", "-q"))
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			if msg := strings.TrimSpace(decodeWSLText(ee.Stderr)); msg != "" {
				return nil, fmt.Errorf("wsl: %s", msg)
			}
		}
		return nil, err
	}
	return parseWSLDistroList(out), nil
}

// parseWSLDistroList reads `wsl.exe -l -q` output (UTF-16LE on Windows).
func parseWSLDistroList(out []byte) []string {
	var names []string
	for _, line := range strings.Split(decodeWSLText(out), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || wslInternalDistro(name) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// wslInternalDistro reports distributions that are Docker's own plumbing.
func wslInternalDistro(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "docker-desktop" || n == "docker-desktop-data"
}

// decodeWSLText reads wsl.exe's own output, which is UTF-16LE; child
// process output passes through as UTF-8 and falls through unchanged.
func decodeWSLText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		return decodeUTF16LE(b[2:])
	}
	n := len(b)
	if n > 64 {
		n = 64
	}
	zeros := 0
	for i := 1; i < n; i += 2 {
		if b[i] == 0 {
			zeros++
		}
	}
	if n >= 4 && zeros*4 >= n {
		return decodeUTF16LE(b)
	}
	return string(b)
}

func decodeUTF16LE(b []byte) string {
	if len(b)%2 == 1 {
		b = b[:len(b)-1]
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return strings.TrimSuffix(string(utf16.Decode(u)), "\x00")
}

// NewWSLContext resolves cfg's root inside the distribution.
func NewWSLContext(ctx context.Context, cfg WSLConfig) (*WSL, error) {
	distro := strings.TrimSpace(cfg.Distro)
	if distro == "" {
		return nil, fmt.Errorf("wsl: distribution name is required")
	}
	if runtime.GOOS != "windows" {
		return nil, fmt.Errorf("wsl: only available on Windows")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg.Distro = distro
	w := &WSL{cfg: cfg, unc: `\\wsl.localhost\` + distro, look: map[string]string{}}
	root, err := w.resolveRoot(ctx)
	if err != nil {
		return nil, err
	}
	w.root = root
	return w, nil
}

// wslRootScript builds the POSIX shell snippet that prints the real path
// of spec ("~" = the login user's home).
func wslRootScript(spec string) string {
	spec = strings.TrimSpace(spec)
	switch {
	case spec == "" || spec == "~":
		return `printf %s "$HOME"`
	case strings.HasPrefix(spec, "~/"):
		return `cd -- "$HOME"/` + shellQuote(spec[2:]) + ` && pwd -P`
	default:
		return `cd -- ` + shellQuote(spec) + ` && pwd -P`
	}
}

func (w *WSL) resolveRoot(ctx context.Context) (string, error) {
	out, err := w.runShell(ctx, wslRootScript(w.cfg.Root))
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(decodeWSLText(out))
	if !strings.HasPrefix(root, "/") {
		return "", fmt.Errorf("wsl: cannot resolve folder %q in %s", w.cfg.Root, w.cfg.Distro)
	}
	return path.Clean(root), nil
}

// wslArgv is the wsl.exe argument vector: global options first, then
// --exec so no interactive shell quoting ever applies.
func wslArgv(cfg WSLConfig, dirAbs, name string, args ...string) []string {
	argv := make([]string, 0, 10+len(args))
	if cfg.User != "" {
		argv = append(argv, "--user", cfg.User)
	}
	argv = append(argv, "--distribution", cfg.Distro, "--cd", dirAbs, "--exec", name)
	return append(argv, args...)
}

func (w *WSL) wslCmd(ctx context.Context, dirAbs, name string, args ...string) *exec.Cmd {
	return procutil.NoWindow(exec.CommandContext(ctx, wslExeName, wslArgv(w.cfg, dirAbs, name, args...)...))
}

// commandFor prefixes git with the non-interactive env it needs; the
// Windows process env does not reach inside the distro.
func (w *WSL) commandFor(ctx context.Context, dirAbs, name string, args ...string) *exec.Cmd {
	if isGitCommand(name) {
		envArgs := append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C", name}, args...)
		return w.wslCmd(ctx, dirAbs, "env", envArgs...)
	}
	return w.wslCmd(ctx, dirAbs, name, args...)
}

func (w *WSL) runShell(ctx context.Context, script string) ([]byte, error) {
	cmd := procutil.NoWindow(exec.CommandContext(ctx, wslExeName, wslArgv(w.cfg, "~", "sh", "-c", script)...))
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			if msg := strings.TrimSpace(decodeWSLText(ee.Stderr)); msg != "" {
				return out, fmt.Errorf("wsl: %s", msg)
			}
		}
		return out, err
	}
	return out, nil
}

func (w *WSL) Distro() string { return w.cfg.Distro }

// User returns the configured login user ("" = distro default).
func (w *WSL) User() string { return w.cfg.User }

func (w *WSL) RootAbs() string { return w.root }

// HomeAbs returns the login home inside the distribution, resolved
// lazily and cached; "" when it cannot be determined.
func (w *WSL) HomeAbs() string {
	w.homeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), wslLookLimit)
		defer cancel()
		out, err := w.runShell(ctx, `printf %s "$HOME"`)
		if err != nil {
			return
		}
		if p := strings.TrimSpace(decodeWSLText(out)); strings.HasPrefix(p, "/") {
			w.home = path.Clean(p)
		}
	})
	return w.home
}

func (w *WSL) RelToAbs(rel string) string {
	cleaned, err := CleanRel(rel)
	if err != nil {
		cleaned = "."
	}
	if cleaned == "." {
		return w.root
	}
	return path.Join(w.root, cleaned)
}

// uncPath maps a distro POSIX path to the Windows WSL share path.
func (w *WSL) uncPath(abs string) string {
	rel := strings.TrimPrefix(path.Clean(abs), "/")
	if rel == "" || rel == "." {
		return w.unc
	}
	return w.unc + `\` + strings.ReplaceAll(rel, "/", `\`)
}

func (w *WSL) AbsURI(abs string) string {
	escaped := escapePathPreservingSlashes(strings.ReplaceAll(abs, "\\", "/"))
	if !strings.HasPrefix(escaped, "/") {
		escaped = "/" + escaped
	}
	return "file://" + escaped
}

func (w *WSL) RelURI(rel string) string { return w.AbsURI(w.RelToAbs(rel)) }

func (w *WSL) uriPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	return u.Path, true
}

func (w *WSL) AbsFromURI(uri string) (string, bool) {
	p, ok := w.uriPath(uri)
	if !ok || p == "" {
		return "", false
	}
	return p, true
}

func (w *WSL) URIToRel(uri string) (string, bool) {
	p, ok := w.uriPath(uri)
	if !ok {
		return "", false
	}
	rel, err := relBetween(w.root, p)
	if err != nil {
		return "", false
	}
	cleaned, err := CleanRel(rel)
	if err != nil {
		return "", false
	}
	return cleaned, true
}

func (w *WSL) relToAbsStrict(rel string) (string, string, error) {
	cleaned, err := CleanRel(rel)
	if err != nil {
		return "", "", err
	}
	if cleaned == "." {
		return cleaned, w.root, nil
	}
	return cleaned, path.Join(w.root, cleaned), nil
}

// ReadAbs reads abs (a distro absolute path, possibly outside the root).
func (w *WSL) ReadAbs(abs string) ([]byte, error) {
	return os.ReadFile(w.uncPath(abs))
}

func (w *WSL) List(ctx context.Context, rel string) ([]DirEntry, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	_, absDir, err := w.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	dir := w.uncPath(absDir)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(ents))
	for _, e := range ents {
		if err := ctxErr(ctx); err != nil {
			return nil, err
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		isDir, size := e.IsDir(), info.Size()
		if e.Type()&os.ModeSymlink != 0 {
			if tgt, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir, size = tgt.IsDir(), tgt.Size()
			}
		}
		out = append(out, DirEntry{Name: e.Name(), IsDir: isDir, Size: size})
	}
	return out, nil
}

func (w *WSL) Stat(ctx context.Context, rel string) (Info, error) {
	if err := ctxErr(ctx); err != nil {
		return Info{}, err
	}
	_, abs, err := w.relToAbsStrict(rel)
	if err != nil {
		return Info{}, err
	}
	fi, err := os.Stat(w.uncPath(abs))
	if err != nil {
		return Info{}, err
	}
	return Info{IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

func (w *WSL) Read(ctx context.Context, rel string) ([]byte, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	_, abs, err := w.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(w.uncPath(abs))
}

// ReadPrefix reads at most n bytes from the start of rel.
func (w *WSL) ReadPrefix(rel string, n int64) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	_, abs, err := w.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(w.uncPath(abs))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

func (w *WSL) Write(ctx context.Context, rel string, data []byte) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	cleaned, abs, err := w.relToAbsStrict(rel)
	if err != nil || cleaned == "." {
		return fmt.Errorf("write: invalid or root path %q", rel)
	}
	dir := w.uncPath(path.Dir(abs))
	tmp, err := os.CreateTemp(dir, ".vsgo-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if fi, err := os.Stat(w.uncPath(abs)); err == nil {
		_ = os.Chmod(tmpName, fi.Mode().Perm())
	}
	return os.Rename(tmpName, w.uncPath(abs))
}

func (w *WSL) MkdirAll(rel string) error {
	_, abs, err := w.relToAbsStrict(rel)
	if err != nil {
		return err
	}
	return os.MkdirAll(w.uncPath(abs), 0o755)
}

// Remove deletes rel under the root; empty/root/escaping/absolute
// rels are refused before any filesystem call.
func (w *WSL) Remove(ctx context.Context, rel string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	cleaned, err := CleanRel(rel)
	if err != nil || cleaned == "." || cleaned == "" {
		return fmt.Errorf("remove: refusing to remove invalid or root path %q", rel)
	}
	return os.RemoveAll(w.uncPath(path.Join(w.root, cleaned)))
}

func (w *WSL) Rename(oldRel, newRel string) error {
	oldClean, err := CleanRel(oldRel)
	if err != nil || oldClean == "." || oldClean == "" {
		return fmt.Errorf("rename: refusing to rename invalid or root path %q", oldRel)
	}
	newClean, err := CleanRel(newRel)
	if err != nil || newClean == "." || newClean == "" {
		return fmt.Errorf("rename: refusing to rename to invalid or root path %q", newRel)
	}
	return os.Rename(w.uncPath(path.Join(w.root, oldClean)), w.uncPath(path.Join(w.root, newClean)))
}

func (w *WSL) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	if w.closed.Load() {
		return nil, errWSLClosed
	}
	_, absDir, err := w.relToAbsStrict(dirRel)
	if err != nil {
		return nil, err
	}
	out, err := w.commandFor(ctx, absDir, name, args...).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return out, fmt.Errorf("transport: %s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(decodeWSLText(ee.Stderr)))
		}
		return out, err
	}
	return out, nil
}

func (w *WSL) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, nil, nil, err
	}
	if w.closed.Load() {
		return nil, nil, nil, errWSLClosed
	}
	_, absDir, err := w.relToAbsStrict(dirRel)
	if err != nil {
		return nil, nil, nil, err
	}
	cmd := w.commandFor(ctx, absDir, name, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	return stdin, stdout, cmd.Wait, nil
}

func (w *WSL) LookPath(name string) bool { return w.resolve(name) != "" }

func (w *WSL) resolve(name string) string {
	if name == "" || w.closed.Load() {
		return ""
	}
	w.lookMu.Lock()
	if p, ok := w.look[name]; ok {
		w.lookMu.Unlock()
		return p
	}
	w.lookMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), wslLookLimit)
	defer cancel()
	out, err := w.runShell(ctx, "command -v -- "+shellQuote(name))
	p := ""
	if err == nil {
		p = strings.TrimSpace(decodeWSLText(out))
	}
	w.lookMu.Lock()
	w.look[name] = p
	w.lookMu.Unlock()
	return p
}

func (w *WSL) Close() error {
	w.closed.Store(true)
	return nil
}
