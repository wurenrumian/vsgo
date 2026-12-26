package transport

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"vsgo/internal/procutil"
)

// Local is a Transport over a local directory.
type Local struct {
	root string // absolute OS path, slash-cleaned per-OS by filepath
}

func NewLocal(root string) (*Local, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("transport: %s is not a directory", root)
	}
	return &Local{root: filepath.Clean(abs)}, nil
}

func (l *Local) RootAbs() string { return l.root }

// Env returns a local process environment value.
func (l *Local) Env(key string) string { return os.Getenv(key) }

func (l *Local) RelToAbs(rel string) string {
	cleaned, err := CleanRel(rel)
	if err != nil {
		cleaned = "."
	}
	if cleaned == "." {
		return l.root
	}
	return filepath.Join(l.root, filepath.FromSlash(cleaned))
}

func (l *Local) AbsURI(abs string) string {
	p := filepath.ToSlash(abs)
	// Leading slash required: bare "E:/..." parses as host "E:".
	escaped := escapePathPreservingSlashes(p)
	if !strings.HasPrefix(escaped, "/") {
		escaped = "/" + escaped
	}
	return "file://" + escaped
}

func (l *Local) RelURI(rel string) string { return l.AbsURI(l.RelToAbs(rel)) }

// uriToAbsPath parses a file URI (scheme, %XX, host-only form, Windows slash trim).
func uriToAbsPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	p := u.Path
	if p == "" && u.Host != "" {
		p = u.Host + p
	}
	if filepath.Separator == '\\' {
		p = strings.TrimPrefix(p, "/") // "/C:/x" -> "C:/x" (also "/D:/" UNC-ish input)
	}
	return filepath.FromSlash(p), true
}

func (l *Local) AbsFromURI(uri string) (string, bool) {
	abs, ok := uriToAbsPath(uri)
	if !ok || abs == "" || !filepath.IsAbs(abs) {
		return "", false
	}
	return filepath.Clean(abs), true
}

func (l *Local) URIToRel(uri string) (string, bool) {
	abs, ok := uriToAbsPath(uri)
	if !ok {
		return "", false
	}
	rel, err := filepath.Rel(l.root, abs)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	cleaned, err := CleanRel(rel)
	if err != nil {
		return "", false
	}
	return cleaned, true
}

// ReadAbs reads abs (an OS absolute path, possibly outside the root).
func (l *Local) ReadAbs(abs string) ([]byte, error) {
	return os.ReadFile(abs)
}

func escapePathPreservingSlashes(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	if strings.HasPrefix(p, "/") {
		return "/" + strings.Join(parts, "/")[1:]
	}
	return strings.Join(parts, "/")
}

func ctxErr(ctx context.Context) error {
	if ctx != nil {
		return ctx.Err()
	}
	return nil
}

func (l *Local) relToAbsStrict(rel string) (string, string, error) {
	cleaned, err := CleanRel(rel)
	if err != nil {
		return "", "", err
	}
	if cleaned == "." {
		return cleaned, l.root, nil
	}
	return cleaned, filepath.Join(l.root, filepath.FromSlash(cleaned)), nil
}

func (l *Local) List(ctx context.Context, rel string) ([]DirEntry, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	_, absDir, err := l.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(absDir)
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
			// Follow symlinks so a linked directory lists as a directory.
			if tgt, err := os.Stat(filepath.Join(absDir, e.Name())); err == nil {
				isDir, size = tgt.IsDir(), tgt.Size()
			}
		}
		out = append(out, DirEntry{Name: e.Name(), IsDir: isDir, Size: size})
	}
	return out, nil
}

func (l *Local) Stat(ctx context.Context, rel string) (Info, error) {
	if err := ctxErr(ctx); err != nil {
		return Info{}, err
	}
	_, abs, err := l.relToAbsStrict(rel)
	if err != nil {
		return Info{}, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return Info{}, err
	}
	return Info{IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

func (l *Local) Read(ctx context.Context, rel string) ([]byte, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	_, abs, err := l.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(abs)
}

// ReadPrefix reads at most n bytes from the start of rel.
func (l *Local) ReadPrefix(rel string, n int64) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	_, abs, err := l.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

func (l *Local) Write(ctx context.Context, rel string, data []byte) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	cleaned, abs, err := l.relToAbsStrict(rel)
	if err != nil || cleaned == "." {
		return fmt.Errorf("write: invalid or root path %q", rel)
	}
	dir := filepath.Dir(abs)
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
	if fi, err := os.Stat(abs); err == nil {
		_ = os.Chmod(tmpName, fi.Mode().Perm())
	}
	return os.Rename(tmpName, abs)
}

func (l *Local) MkdirAll(rel string) error {
	_, abs, err := l.relToAbsStrict(rel)
	if err != nil {
		return err
	}
	return os.MkdirAll(abs, 0o755)
}

// Remove deletes rel under the root; empty/root/escaping/absolute
// rels are refused before any filesystem call.
func (l *Local) Remove(ctx context.Context, rel string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	cleaned, err := CleanRel(rel)
	if err != nil || cleaned == "." || cleaned == "" {
		return fmt.Errorf("remove: refusing to remove invalid or root path %q", rel)
	}
	return os.RemoveAll(filepath.Join(l.root, filepath.FromSlash(cleaned)))
}

func (l *Local) Rename(oldRel, newRel string) error {
	oldClean, err := CleanRel(oldRel)
	if err != nil || oldClean == "." || oldClean == "" {
		return fmt.Errorf("rename: refusing to rename invalid or root path %q", oldRel)
	}
	newClean, err := CleanRel(newRel)
	if err != nil || newClean == "." || newClean == "" {
		return fmt.Errorf("rename: refusing to rename to invalid or root path %q", newRel)
	}
	return os.Rename(
		filepath.Join(l.root, filepath.FromSlash(oldClean)),
		filepath.Join(l.root, filepath.FromSlash(newClean)),
	)
}

// isGitCommand reports whether name's base is git or git.exe (any case, either separator).
func isGitCommand(name string) bool {
	base := name
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.ToLower(base)
	return base == "git" || base == "git.exe"
}

// gitEnv copies environ, forcing non-interactive git vars and defaulting the rest; one entry per key.
func gitEnv(environ []string) []string {
	type kv struct{ key, val string }
	forced := []kv{{"GIT_TERMINAL_PROMPT", "GIT_TERMINAL_PROMPT=0"}, {"GIT_EDITOR", "GIT_EDITOR=true"}}
	defaults := []kv{{"GIT_SSH_COMMAND", "GIT_SSH_COMMAND=ssh -oBatchMode=yes"}, {"LC_ALL", "LC_ALL=C"}}
	normKey := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	isForced := func(key string) (string, bool) {
		nk := normKey(key)
		for _, p := range forced {
			if normKey(p.key) == nk {
				return p.val, true
			}
		}
		return "", false
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(environ)+len(forced)+len(defaults))
	for _, e := range environ {
		key := e
		if before, _, ok := strings.Cut(e, "="); ok {
			key = before
		}
		nk := normKey(key)
		if seen[nk] {
			continue
		}
		seen[nk] = true
		if v, ok := isForced(key); ok {
			out = append(out, v)
		} else {
			out = append(out, e)
		}
	}
	for _, p := range forced {
		if !seen[normKey(p.key)] {
			out = append(out, p.val)
		}
	}
	for _, p := range defaults {
		if !seen[normKey(p.key)] {
			out = append(out, p.val)
		}
	}
	return out
}

func (l *Local) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	_, absDir, err := l.relToAbsStrict(dirRel)
	if err != nil {
		return nil, err
	}
	cmd := procutil.NoWindow(exec.CommandContext(ctx, name, args...))
	if isGitCommand(name) {
		cmd.Env = gitEnv(os.Environ())
	}
	cmd.Dir = absDir
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return out, fmt.Errorf("transport: %s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return out, err
	}
	return out, nil
}

func (l *Local) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	_, absDir, err := l.relToAbsStrict(dirRel)
	if err != nil {
		return nil, nil, nil, err
	}
	cmd := procutil.NoWindow(exec.CommandContext(ctx, name, args...))
	if isGitCommand(name) {
		cmd.Env = gitEnv(os.Environ())
	}
	cmd.Dir = absDir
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

func (l *Local) LookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (l *Local) Close() error { return nil }
