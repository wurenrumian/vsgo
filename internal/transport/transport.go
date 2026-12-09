// Package transport abstracts "the machine where the project files live":
// a local directory (os/exec) or a remote host over SSH (SFTP + exec).
// Everything above this layer — buffers, LSP, git — only ever sees
// workspace-relative paths with forward slashes, never OS paths.
package transport

import (
	"context"
	"io"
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

// Transport is one project's connection to the machine hosting it.
// Rel paths are slash-separated, relative to the project root ("." is the
// root itself). Implementations must reject rel paths escaping the root.
type Transport interface {
	// RootAbs is the project root in the hosting machine's own path form
	// (a Windows path locally, a POSIX path remotely).
	RootAbs() string
	// RelToAbs converts a rel path to the hosting machine's absolute path.
	RelToAbs(rel string) string
	// AbsURI converts a hosting-machine absolute path to a file:// URI.
	AbsURI(abs string) string
	// URIToRel converts a file:// URI back to a rel path. ok is false when
	// the URI is not a file URI under the project root.
	URIToRel(uri string) (rel string, ok bool)
	// RelURI is RelToAbs + AbsURI.
	RelURI(rel string) string

	List(rel string) ([]DirEntry, error)
	Stat(rel string) (Info, error)
	Read(rel string) ([]byte, error)
	// Write creates or truncates the file; implementations write atomically
	// (temp file + rename) where the protocol allows it.
	Write(rel string, data []byte) error
	MkdirAll(rel string) error
	Remove(rel string) error
	Rename(oldRel, newRel string) error

	// Run runs a short command on the hosting machine in dirRel and
	// returns its stdout. Used for git, rg and friends.
	Run(ctx context.Context, dirRel, name string, args ...string) ([]byte, error)
	// Launch starts a long-running command (a language server) with piped
	// stdio. wait blocks until the process exits.
	Launch(ctx context.Context, dirRel, name string, args ...string) (stdin io.WriteCloser, stdout io.Reader, wait func() error, err error)
	// LookPath reports whether a command exists on the hosting machine.
	LookPath(name string) bool

	Close() error
}

// CleanRel normalizes a rel path: slash-separated, no "." or ".." segments
// escaping the root. Returns "." for the root itself.
func CleanRel(rel string) (string, error) {
	if rel == "" || rel == "." {
		return ".", nil
	}
	return cleanRel(rel)
}
