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

func (s *SSH) List(ctx context.Context, rel string) ([]DirEntry, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	return runWithCtx(ctx, func() ([]DirEntry, error) {
		fis, err := s.sftp.ReadDir(s.RelToAbs(rel))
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
				if tgt, err := s.sftp.Stat(s.RelToAbs(path.Join(rel, fi.Name()))); err == nil {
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
	return runWithCtx(ctx, func() (Info, error) {
		fi, err := s.sftp.Stat(s.RelToAbs(rel))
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
	type res struct {
		data []byte
		info Info
	}
	r, err := runWithCtx(ctx, func() (res, error) {
		f, err := s.sftp.Open(s.RelToAbs(rel))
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
	return runWithCtx(ctx, func() ([]byte, error) {
		return s.ReadAbs(s.RelToAbs(rel))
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
	f, err := s.sftp.Open(s.RelToAbs(rel))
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
	if err := ctxErr(ctx); err != nil {
		return err
	}
	abs := s.RelToAbs(rel)
	dir := path.Dir(abs)
	tmpName := path.Join(dir, ".vsgo-tmp-"+randomSuffix())
	f, err := s.sftp.Create(tmpName)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = s.sftp.Remove(tmpName)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if fi, err := s.sftp.Stat(abs); err == nil {
		_ = s.sftp.Chmod(tmpName, fi.Mode().Perm())
	}
	if err := s.renameOver(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
	return nil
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
	return s.sftp.MkdirAll(s.RelToAbs(rel))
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
	if err := ctxErr(ctx); err != nil {
		return err
	}
	return s.sftp.RemoveAll(path.Join(s.root, cleaned))
}

func (s *SSH) Rename(oldRel, newRel string) error {
	if s.closed.Load() {
		return errClosed
	}
	return s.renameOver(s.RelToAbs(oldRel), s.RelToAbs(newRel))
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
		af := context.AfterFunc(ctx, func() { sess.Close() })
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

// resolveContext is resolve bounded by ctx (plus a 5s probe budget);
// cancellation/timeout is transient and never cached.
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
	// lookMu held across the probe: single-flight per name (runRaw avoids re-entry).
	s.lookMu.Lock()
	defer s.lookMu.Unlock()
	if cached, seen := s.lookCache[name]; seen {
		return cached
	}
	resolved := ""
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// ranClean (exit nonzero) is cacheable absence; transport/timeout
	// failures are transient and must never cache "".
	ranClean := func(err error) bool {
		var exitErr *ssh.ExitError
		return errors.As(err, &exitErr)
	}
	out, err := s.runRaw(pctx, ".", "command", "-v", name)
	found := false
	if err == nil && len(bytes.TrimSpace(out)) > 0 {
		resolved = name // on PATH; let the shell find it
		found = true
	} else if err == nil || ranClean(err) {
		candidates := []string{
			s.home + "/go/bin/" + name,
			s.home + "/.local/bin/" + name,
			"/usr/local/bin/" + name,
			s.home + "/bin/" + name,
		}
		cacheable := err == nil || ranClean(err)
		for _, cand := range candidates {
			if pctx.Err() != nil {
				return "" // cancelled/timed out: transient, do not cache
			}
			_, cerr := s.runRaw(pctx, ".", "test", "-x", cand)
			if cerr == nil {
				resolved = cand
				found = true
				break
			}
			if !ranClean(cerr) || pctx.Err() != nil {
				cacheable = false
				break
			}
		}
		if !found && !cacheable {
			return "" // transient failure: retry next call, do not cache
		}
	} else {
		return "" // transient first-probe failure: do not cache
	}
	s.lookCache[name] = resolved
	return resolved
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
