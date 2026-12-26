package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// runWithCtx runs a read-only SFTP call and unblocks the caller promptly
// if ctx is cancelled. A nil or non-cancellable ctx runs inline.
func runWithCtx[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	var zero T
	if err := ctxErr(ctx); err != nil {
		return zero, err
	}
	if ctx == nil || ctx.Done() == nil {
		return fn()
	}
	type res struct {
		val T
		err error
	}
	ch := make(chan res, 1)
	go func() {
		v, err := fn()
		ch <- res{val: v, err: err}
	}()
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case r := <-ch:
		return r.val, r.err
	}
}

func (s *SSH) relToAbsStrict(rel string) (string, string, error) {
	cleaned, err := CleanRel(rel)
	if err != nil {
		return "", "", err
	}
	if cleaned == "." {
		return cleaned, s.root, nil
	}
	return cleaned, path.Join(s.root, cleaned), nil
}

func (s *SSH) List(ctx context.Context, rel string) ([]DirEntry, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	cleaned, absDir, err := s.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	return runWithCtx(ctx, func() ([]DirEntry, error) {
		fis, err := s.sftp.ReadDir(absDir)
		if err != nil {
			return nil, err
		}
		out := make([]DirEntry, 0, len(fis))
		for _, fi := range fis {
			if err := ctxErr(ctx); err != nil {
				return nil, err
			}
			isDir, size := fi.IsDir(), fi.Size()
			if fi.Mode()&os.ModeSymlink != 0 {
				// Follow symlinks so a linked directory lists as a directory.
				if tgt, err := s.sftp.Stat(s.RelToAbs(path.Join(cleaned, fi.Name()))); err == nil {
					isDir, size = tgt.IsDir(), tgt.Size()
				}
			}
			out = append(out, DirEntry{Name: fi.Name(), IsDir: isDir, Size: size})
		}
		return out, nil
	})
}

func (s *SSH) Stat(ctx context.Context, rel string) (Info, error) {
	if s.closed.Load() {
		return Info{}, errClosed
	}
	_, abs, err := s.relToAbsStrict(rel)
	if err != nil {
		return Info{}, err
	}
	return runWithCtx(ctx, func() (Info, error) {
		fi, err := s.sftp.Stat(abs)
		if err != nil {
			return Info{}, err
		}
		return Info{IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()}, nil
	})
}

// ReadAbs reads a remote absolute POSIX path over SFTP using f.WriteTo so
// pkg/sftp's concurrent read pipeline handles multi-packet files in parallel.
func (s *SSH) ReadAbs(abs string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	f, err := s.sftp.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var buf bytes.Buffer
	if _, err := f.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ReadWithInfo opens rel once, fstats the handle, enforces maxBytes before
// transferring, and reads via f.WriteTo (saves one path-Stat RTT over Stat+Read).
func (s *SSH) ReadWithInfo(ctx context.Context, rel string, maxBytes int64) ([]byte, Info, error) {
	if s.closed.Load() {
		return nil, Info{}, errClosed
	}
	_, abs, err := s.relToAbsStrict(rel)
	if err != nil {
		return nil, Info{}, err
	}
	type res struct {
		data []byte
		info Info
	}
	r, err := runWithCtx(ctx, func() (res, error) {
		f, err := s.sftp.Open(abs)
		if err != nil {
			return res{}, err
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return res{}, err
		}
		info := Info{IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()}
		if info.IsDir {
			return res{info: info}, nil
		}
		if maxBytes > 0 && info.Size > maxBytes {
			return res{info: info}, nil
		}
		// Small files (<=32 KiB) fit in a single SFTP packet: io.ReadAll avoids
		// f.WriteTo's extra internal Fstat round-trip; larger files use WriteTo's
		// concurrent multi-packet pipeline.
		if info.Size > 0 && info.Size <= 32*1024 {
			data, err := io.ReadAll(f)
			return res{data: data, info: info}, err
		}
		var buf bytes.Buffer
		if info.Size > 0 {
			buf.Grow(int(info.Size))
		}
		if _, err := f.WriteTo(&buf); err != nil {
			return res{}, err
		}
		return res{data: buf.Bytes(), info: info}, nil
	})
	return r.data, r.info, err
}

func (s *SSH) Read(ctx context.Context, rel string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	_, abs, err := s.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	return runWithCtx(ctx, func() ([]byte, error) {
		return s.ReadAbs(abs)
	})
}

// ReadPrefix reads at most n bytes from the start of rel over SFTP.
func (s *SSH) ReadPrefix(rel string, n int64) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	if s.closed.Load() {
		return nil, errClosed
	}
	_, abs, err := s.relToAbsStrict(rel)
	if err != nil {
		return nil, err
	}
	f, err := s.sftp.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

func (s *SSH) Write(ctx context.Context, rel string, data []byte) error {
	if s.closed.Load() {
		return errClosed
	}
	cleaned, abs, err := s.relToAbsStrict(rel)
	if err != nil || cleaned == "." {
		return fmt.Errorf("write: invalid or root path %q", rel)
	}
	_, err = runWithCtx(ctx, func() (struct{}, error) {
		dir := path.Dir(abs)
		tmpName := path.Join(dir, ".vsgo-tmp-"+randomSuffix())
		f, err := s.sftp.Create(tmpName)
		if err != nil {
			return struct{}{}, err
		}
		cleanup := true
		defer func() {
			if cleanup {
				_ = s.sftp.Remove(tmpName)
			}
		}()
		if _, err := f.Write(data); err != nil {
			f.Close()
			return struct{}{}, err
		}
		if err := f.Close(); err != nil {
			return struct{}{}, err
		}
		if err := ctxErr(ctx); err != nil {
			return struct{}{}, err
		}
		if fi, err := s.sftp.Stat(abs); err == nil {
			_ = s.sftp.Chmod(tmpName, fi.Mode().Perm())
		}
		if err := s.renameOver(tmpName, abs); err != nil {
			return struct{}{}, err
		}
		cleanup = false
		return struct{}{}, nil
	})
	return err
}

// renameOver overwrites: posix-rename extension, else backup swap
// (destination restored on failure, never deleted mid-flight).
func (s *SSH) renameOver(oldPath, newPath string) error {
	if err := s.sftp.PosixRename(oldPath, newPath); err == nil {
		return nil
	}
	origErr := s.sftp.Rename(oldPath, newPath)
	if origErr == nil {
		return nil
	}
	if _, err := s.sftp.Stat(newPath); err != nil {
		return origErr
	}
	backupPath := newPath + ".vsgo-backup-" + randomSuffix()
	if err := s.sftp.Rename(newPath, backupPath); err != nil {
		return origErr
	}
	if err := s.sftp.Rename(oldPath, newPath); err != nil {
		_ = s.sftp.Rename(backupPath, newPath) // best-effort restore
		return err
	}
	_ = s.sftp.RemoveAll(backupPath) // best-effort cleanup
	return nil
}

func randomSuffix() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "fallback"
	}
	return hex.EncodeToString(b[:])
}

func (s *SSH) MkdirAll(rel string) error {
	if s.closed.Load() {
		return errClosed
	}
	_, abs, err := s.relToAbsStrict(rel)
	if err != nil {
		return err
	}
	return s.sftp.MkdirAll(abs)
}

// Remove refuses empty/root/escaping/absolute rels before any SFTP
// call: RelToAbs would map them onto the root itself.
func (s *SSH) Remove(ctx context.Context, rel string) error {
	cleaned, err := CleanRel(rel)
	if err != nil || cleaned == "." || cleaned == "" {
		return fmt.Errorf("remove: refusing to remove invalid or root path %q", rel)
	}
	if s.closed.Load() {
		return errClosed
	}
	_, err = runWithCtx(ctx, func() (struct{}, error) {
		return struct{}{}, s.sftp.RemoveAll(path.Join(s.root, cleaned))
	})
	return err
}

func (s *SSH) Rename(oldRel, newRel string) error {
	oldClean, err := CleanRel(oldRel)
	if err != nil || oldClean == "." || oldClean == "" {
		return fmt.Errorf("rename: refusing to rename invalid or root path %q", oldRel)
	}
	newClean, err := CleanRel(newRel)
	if err != nil || newClean == "." || newClean == "" {
		return fmt.Errorf("rename: refusing to rename to invalid or root path %q", newRel)
	}
	if s.closed.Load() {
		return errClosed
	}
	return s.renameOver(path.Join(s.root, oldClean), path.Join(s.root, newClean))
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r))
	}) == -1 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// newSession honours ctx via context.AfterFunc (no parked goroutine);
// the returned stop MUST be called to unregister the hook.
func (s *SSH) newSession(ctx context.Context, dirRel string) (*ssh.Session, func(), error) {
	if s.closed.Load() {
		return nil, nil, errClosed
	}
	sess, err := s.conn.NewSession()
	if err != nil {
		return nil, nil, err
	}
	stop := func() {}
	if ctx != nil && ctx.Done() != nil {
		af := context.AfterFunc(ctx, func() {
			// Best-effort SIGTERM before closing the channel so remote
			// rg/LSP/git children do not linger as orphans.
			_ = sess.Signal(ssh.SIGTERM)
			_ = sess.Close()
		})
		stop = func() { af() }
	}
	_ = dirRel // working directory is applied via `cd` in the command (see execCommand)
	return sess, stop, nil
}

func (s *SSH) execCommand(dirRel, name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, shellQuote(name))
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	cmd := "cd -- " + shellQuote(s.RelToAbs(dirRel)) + " && "
	// exec replaces the login shell so sess.Signal(SIGTERM) reaches the
	// actual child instead of killing only the wrapper and orphaning it.
	cmd += "exec "
	if isGitCommand(name) {
		cmd += "env 'GIT_TERMINAL_PROMPT=0' 'GIT_EDITOR=true' 'GIT_SSH_COMMAND=ssh -oBatchMode=yes' 'LC_ALL=C' "
	}
	return cmd + strings.Join(parts, " ")
}

func (s *SSH) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	if resolved := s.resolveContext(ctx, name); resolved != "" {
		name = resolved
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sess, stop, err := s.newSession(ctx, dirRel)
	if err != nil {
		return nil, err
	}
	defer stop()
	defer sess.Close()
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if err := sess.Run(s.execCommand(dirRel, name, args)); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("ssh exec %s: %s (%v)", name, msg, err)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

func (s *SSH) Launch(ctx context.Context, dirRel, name string, args ...string) (io.WriteCloser, io.Reader, func() error, error) {
	if s.closed.Load() {
		return nil, nil, nil, errClosed
	}
	if resolved := s.resolveContext(ctx, name); resolved != "" {
		name = resolved
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, nil, nil, ctx.Err()
	}
	sess, stop, err := s.newSession(ctx, dirRel)
	if err != nil {
		return nil, nil, nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		stop()
		sess.Close()
		return nil, nil, nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		stop()
		sess.Close()
		return nil, nil, nil, err
	}
	if err := sess.Start(s.execCommand(dirRel, name, args)); err != nil {
		stop()
		sess.Close()
		return nil, nil, nil, err
	}
	wait := func() error {
		err := sess.Wait()
		stop()
		sess.Close()
		return err
	}
	return stdin, stdout, wait, nil
}

func (s *SSH) LookPath(name string) bool { return s.resolve(name) != "" }

// resolve finds a command: PATH first, then install locations a
// non-login SSH session's PATH misses (e.g. ~/go/bin).
func (s *SSH) resolve(name string) string {
	return s.resolveContext(context.Background(), name)
}

type resolveCall struct {
	done     chan struct{}
	resolved string
	cached   bool
}

// resolveContext is resolve bounded by ctx (plus a 5s probe budget);
// cancellation/timeout is transient and never cached. Single-flight per
// command name so concurrent resolves for different commands run in parallel.
func (s *SSH) resolveContext(ctx context.Context, name string) string {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ""
	}
	if strings.Contains(name, "/") {
		return name
	}
	if s.closed.Load() {
		return ""
	}
	s.lookMu.Lock()
	if cached, seen := s.lookCache[name]; seen {
		s.lookMu.Unlock()
		return cached
	}
	if call, busy := s.lookInflight[name]; busy {
		s.lookMu.Unlock()
		select {
		case <-call.done:
			if call.cached {
				return call.resolved
			}
			// Previous caller had a transient failure; fall through to retry if ctx still alive.
			if ctx.Err() != nil {
				return ""
			}
			return s.resolveContext(ctx, name)
		case <-ctx.Done():
			return ""
		}
	}
	call := &resolveCall{done: make(chan struct{})}
	if s.lookInflight == nil {
		s.lookInflight = map[string]*resolveCall{}
	}
	s.lookInflight[name] = call
	s.lookMu.Unlock()

	resolved, cacheable := s.probeCommandPath(ctx, name)

	s.lookMu.Lock()
	delete(s.lookInflight, name)
	if cacheable {
		s.lookCache[name] = resolved
	}
	call.resolved = resolved
	call.cached = cacheable
	close(call.done)
	s.lookMu.Unlock()
	return resolved
}

func (s *SSH) probeCommandPath(ctx context.Context, name string) (string, bool) {
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := s.runRaw(pctx, ".", "sh", "-c", s.probeCommandScript(name))
	if err != nil {
		// A clean remote exit means the script ran and found nothing;
		// anything else is a transport failure and must not be cached.
		if _, ok := errors.AsType[*ssh.ExitError](err); ok {
			return "", true
		}
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// probeCommandScript probes PATH, the install locations a non-login SSH
// session misses, and nvm node bins in one shell round-trip instead of
// one RTT per candidate (12 RTT -> 1). It prints the resolved command
// path (or the bare name for a PATH hit) and exits 0 either way; an
// empty output means genuinely absent.
func (s *SSH) probeCommandScript(name string) string {
	var b strings.Builder
	// PATH first: print the bare name so the shell resolves it as usual.
	b.WriteString("if command -v ")
	b.WriteString(shellQuote(name))
	b.WriteString(" >/dev/null 2>&1; then printf '%s\\n' ")
	b.WriteString(shellQuote(name))
	b.WriteString("; exit 0; fi\n")
	candidates := []string{
		s.home + "/go/bin/" + name,
		s.home + "/.cargo/bin/" + name,
		s.home + "/.local/bin/" + name,
		"/opt/homebrew/bin/" + name,
		"/usr/local/bin/" + name,
		s.home + "/bin/" + name,
		s.home + "/.pyenv/shims/" + name,
		s.home + "/miniconda3/bin/" + name,
		s.home + "/anaconda3/bin/" + name,
		s.home + "/.local/share/mise/shims/" + name,
	}
	b.WriteString("for p in")
	for _, cand := range candidates {
		b.WriteString(" ")
		b.WriteString(shellQuote(cand))
	}
	b.WriteString("; do if [ -x \"$p\" ]; then printf '%s\\n' \"$p\"; exit 0; fi; done\n")
	b.WriteString(fmt.Sprintf("for f in %s/.nvm/versions/node/*/bin/%s; do if [ -x \"$f\" ]; then printf '%%s\\n' \"$f\"; exit 0; fi; done\n", shellQuote(s.home), shellQuote(name)))
	b.WriteString("exit 0\n")
	return b.String()
}

func (s *SSH) runRaw(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	sess, stop, err := s.newSession(ctx, dirRel)
	if err != nil {
		return nil, err
	}
	defer stop()
	defer sess.Close()
	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	if err := sess.Run(s.execCommand(dirRel, name, args)); err != nil {
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}
