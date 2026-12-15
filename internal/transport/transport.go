// Package transport abstracts the machine hosting the project files:
// callers only see slash-separated paths relative to the project root.
package transport

import (
	"context"
	"io"
	"runtime"
	"time"
)

// DirEntry is one entry of a directory listing.
type DirEntry struct {
	Name  string
	IsDir bool
	Size  int64
}

// Info is the stat result the editor needs.
type Info struct {
	IsDir   bool
	Size    int64
	ModTime time.Time
}

// Transport is one project's connection to its hosting machine. Rel
// paths are slash-separated; implementations must reject root escapes.
type Transport interface {
	// RootAbs is the project root in the hosting machine's path form.
	RootAbs() string
	// RelToAbs converts a rel path to the hosting machine's absolute path.
	RelToAbs(rel string) string
	// AbsURI converts a hosting-machine absolute path to a file:// URI.
	AbsURI(abs string) string
	// URIToRel converts a file:// URI under the root to a rel path.
	URIToRel(uri string) (rel string, ok bool)
	// AbsFromURI converts a file:// URI to a hosting-machine absolute
	// path; ok=false if the URI cannot belong to this machine/connection.
	AbsFromURI(uri string) (abs string, ok bool)
	// ReadAbs reads a whole file by hosting-machine absolute path.
	ReadAbs(abs string) ([]byte, error)
	// RelURI is RelToAbs + AbsURI.
	RelURI(rel string) string

	List(ctx context.Context, rel string) ([]DirEntry, error)
	Stat(ctx context.Context, rel string) (Info, error)
	Read(ctx context.Context, rel string) ([]byte, error)
	// ReadPrefix reads at most n bytes from the start of rel.
	ReadPrefix(rel string, n int64) ([]byte, error)
	// Write creates/truncates rel; atomic (temp+rename) where possible.
	Write(ctx context.Context, rel string, data []byte) error
	MkdirAll(rel string) error
	Remove(ctx context.Context, rel string) error
	Rename(oldRel, newRel string) error

	// Run runs a short command in dirRel and returns stdout.
	Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error)
	// Launch starts a long-running command with piped stdio.
	Launch(ctx context.Context, dirRel, name string, args ...string) (stdin io.WriteCloser, stdout io.Reader, wait func() error, err error)
	// LookPath reports whether a command exists on the hosting machine.
	LookPath(name string) bool

	Close() error
}

// CaseInsensitiveOS reports whether goos defaults to a case-insensitive
// local filesystem (Windows NTFS and macOS default APFS).
func CaseInsensitiveOS(goos string) bool {
	return goos == "windows" || goos == "darwin"
}

// CaseInsensitiveLocalFS reports whether the local host OS defaults to a
// case-insensitive filesystem.
func CaseInsensitiveLocalFS() bool {
	return CaseInsensitiveOS(runtime.GOOS)
}

// CaseInsensitiveTransport reports whether paths on t should be case-folded.
// Remote SSH targets are assumed POSIX case-sensitive regardless of client OS.
func CaseInsensitiveTransport(t Transport) bool {
	if _, isSSH := t.(*SSH); isSSH {
		return false
	}
	return CaseInsensitiveLocalFS()
}

// CleanRel normalizes a slash rel path; "." is the root itself.
func CleanRel(rel string) (string, error) {
	if rel == "" || rel == "." {
		return ".", nil
	}
	return cleanRel(rel)
}
