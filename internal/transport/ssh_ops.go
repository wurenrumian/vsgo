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

func (s *SSH) List(rel string) ([]DirEntry, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	fis, err := s.sftp.ReadDir(s.RelToAbs(rel))
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(fis))
	for _, fi := range fis {
		isDir, size := fi.IsDir(), fi.Size()
		if fi.Mode()&os.ModeSymlink != 0 {
			// SFTP ReadDir reports the link itself: follow it so
			// a symlinked directory lists as a directory (and a
			// broken symlink keeps IsDir=false without failing
			// the whole listing).
			if tgt, err := s.sftp.Stat(s.RelToAbs(path.Join(rel, fi.Name()))); err == nil {
				isDir, size = tgt.IsDir(), tgt.Size()
			}
		}
		out = append(out, DirEntry{Name: fi.Name(), IsDir: isDir, Size: size})
	}
	return out, nil
}

func (s *SSH) Stat(rel string) (Info, error) {
	if s.closed.Load() {
		return Info{}, errClosed
	}
	fi, err := s.sftp.Stat(s.RelToAbs(rel))
	if err != nil {
		return Info{}, err
	}
	return Info{IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

// ReadAbs reads abs (a remote absolute POSIX path, possibly outside
// the project root) over SFTP.
func (s *SSH) ReadAbs(abs string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	f, err := s.sftp.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func (s *SSH) Read(rel string) ([]byte, error) {
	return s.ReadAbs(s.RelToAbs(rel))
}

func (s *SSH) Write(rel string, data []byte) error {
	if s.closed.Load() {
		return errClosed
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
	if fi, err := s.sftp.Stat(abs); err == nil {
		_ = s.sftp.Chmod(tmpName, fi.Mode().Perm())
	}
	if err := s.renameOver(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// renameOver renames, replacing the destination when it exists. Plain
// SSH_FXP_RENAME refuses to overwrite on OpenSSH servers; the
// posix-rename@openssh.com extension overwrites atomically. The last
// resort is a backup swap: move the destination aside to a unique
// sibling, rename the source in, and put the destination back if
// that rename fails — the destination is never deleted mid-flight.
func (s *SSH) renameOver(oldPath, newPath string) error {
	if err := s.sftp.PosixRename(oldPath, newPath); err == nil {
		return nil
	}
	origErr := s.sftp.Rename(oldPath, newPath)
	if origErr == nil {
		return nil
	}
	if _, err := s.sftp.Stat(newPath); err != nil {
		// No destination to preserve: surface the rename failure.
		return origErr
	}
	backupPath := newPath + ".vsgo-backup-" + randomSuffix()
	if err := s.sftp.Rename(newPath, backupPath); err != nil {
		// Destination untouched: never got moved aside.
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

// Remove deletes rel under the project root. Empty, root ("."),
// escaping ("../x") and absolute rels are refused before any SFTP
// call: RelToAbs maps all of them onto the root itself, so a direct
// RemoveAll(RelToAbs(rel)) would delete the whole remote project.
func (s *SSH) Remove(rel string) error {
	cleaned, err := CleanRel(rel)
	if err != nil || cleaned == "." || cleaned == "" {
		return fmt.Errorf("remove: refusing to remove invalid or root path %q", rel)
	}
	if s.closed.Load() {
		return errClosed
	}
	return s.sftp.RemoveAll(path.Join(s.root, cleaned))
}

func (s *SSH) Rename(oldRel, newRel string) error {
	if s.closed.Load() {
		return errClosed
	}
	return s.renameOver(s.RelToAbs(oldRel), s.RelToAbs(newRel))
}

// shellQuote quotes one argument for a POSIX shell command line.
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

// newSession opens an exec session and honours ctx cancellation:
// when ctx is done the session is closed. The returned stop func
// MUST be called when the session is finished — it unregisters the
// cancellation hook. The old goroutine-per-session design leaked
// one goroutine per exec forever when ctx was Background (its Done
// channel is nil, so the goroutine blocked for the process life)
// and until bundle teardown for cancellable ctxs; context.AfterFunc
// parks no goroutine while waiting and the stop func bounds its
// registration to the session's life.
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

// execCommand builds the remote command line: cd into the dir, then run.
func (s *SSH) execCommand(dirRel, name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, shellQuote(name))
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	return "cd -- " + shellQuote(s.RelToAbs(dirRel)) + " && " + strings.Join(parts, " ")
}

func (s *SSH) Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error) {
	if s.closed.Load() {
		return nil, errClosed
	}
	if resolved := s.resolve(name); resolved != "" {
		name = resolved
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
	if resolved := s.resolve(name); resolved != "" {
		name = resolved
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

// resolve finds a command on the remote: PATH first, then the usual
// install locations that a non-login SSH session's PATH misses
// (~/go/bin is the classic: `go install` lands there, sshd's PATH
// typically does not include it).
func (s *SSH) resolve(name string) string {
	if strings.Contains(name, "/") {
		return name
	}
	if s.closed.Load() {
		return ""
	}
	// Single flight per name: lookMu is held across the probe, so
	// concurrent first-time Runs for the same command share one
	// probe sequence instead of racing duplicate exec sessions
	// (runRaw never takes lookMu, so no re-entry deadlock). Probes
	// for different names serialize too — first-probe cost only,
	// every later call is a cache hit.
	s.lookMu.Lock()
	defer s.lookMu.Unlock()
	if cached, seen := s.lookCache[name]; seen {
		return cached
	}
	resolved := ""
	// Bounded probe: one 5s context for the whole sequence (the
	// old Background context could hang lookMu — and every Run
	// queued behind it — forever on a stalled server).
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// ranClean separates "the probe session ran and exited nonzero"
	// (command genuinely absent — cacheable) from transport /
	// session-open / timeout failures (transient — NEVER cache "",
	// the old code poisoned the cache for the session's life).
	ranClean := func(err error) bool {
		var exitErr *ssh.ExitError
		return errors.As(err, &exitErr)
	}
	// Raw probe without resolve() recursion: run the session directly.
	out, err := s.runRaw(ctx, ".", "command", "-v", name)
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
			_, cerr := s.runRaw(ctx, ".", "test", "-x", cand)
			if cerr == nil {
				resolved = cand
				found = true
				break
			}
			if !ranClean(cerr) {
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

// runRaw is Run without command resolution (used by resolve itself).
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
