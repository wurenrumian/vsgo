// Package buffers owns the open documents: the mapping from project-
// relative paths to editor buffers, reading/writing through a transport,
// and detecting changes made outside the editor.
package buffers

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// MaxOpenSize is the largest file the editor will open as editable text.
const MaxOpenSize = 8 << 20 // 8 MiB

// ImageExts are the extensions opened as read-only image previews
// rather than editable text (T-0022): the bytes ride the Doc and the
// app decodes them from bytes read through the project Transport,
// never a local path, so a remote project's pictures still come from
// the remote machine.
var ImageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp"}

// IsImagePath reports whether rel names an image preview file.
func IsImagePath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	for _, e := range ImageExts {
		if ext == e {
			return true
		}
	}
	return false
}

// ErrImageReadOnly is returned when saving an image doc: previews are
// read-only and must never rewrite the picture bytes.
var ErrImageReadOnly = errors.New("binary file, read-only preview")

// Doc is one open file.
type Doc struct {
	Rel    string // project-relative, slash-separated
	Buffer *editor.Buffer
	State  *editor.State

	// IsImage marks a read-only picture preview: ImageData holds the
	// bytes as read through the Transport, and Buffer stays empty
	// (never modified, never saved).
	IsImage   bool
	ImageData []byte

	uri string

	// DiskMod/DiskSize describe the file as last read or written by us,
	// for external-change detection.
	DiskMod  time.Time
	DiskSize int64
	// Conflict is set (by the app's poller) when the file changed on disk
	// while the buffer has unsaved edits.
	Conflict bool

	// Transient marks a preview tab (VS Code/Mayoi semantics): opened
	// casually by a single click, replaced by the next preview, and
	// pinned permanently by an edit or an explicit open. Rendered
	// italic. Owned by the app layer.
	Transient bool

	lastDiagnostics []editor.Diagnostic
}

// URI implements lsp.DocSource (uri stored at open time).
func (d *Doc) URI() string { return d.uri }

func (d *Doc) LanguageID() string {
	return lsp.LanguageIDForPath(d.Rel)
}

// Snapshot implements lsp.DocSource.
func (d *Doc) Snapshot() editor.Snapshot { return d.Buffer.Snapshot() }

// Diagnostics returns the last diagnostics delivered for this doc.
func (d *Doc) Diagnostics() []editor.Diagnostic { return d.lastDiagnostics }

// SetDiagnostics replaces the doc's diagnostics (called on the UI thread).
func (d *Doc) SetDiagnostics(diags []editor.Diagnostic) { d.lastDiagnostics = diags }

// Name is the tab label.
func (d *Doc) Name() string { return path.Base(d.Rel) }

// Manager is the registry of open docs for one project.
type Manager struct {
	t     transport.Transport
	docs  map[string]*Doc // by rel
	order []string        // open order of rels
}

// NewManager creates an empty registry over a transport.
func NewManager(t transport.Transport) *Manager {
	return &Manager{t: t, docs: map[string]*Doc{}}
}

// Transport exposes the underlying transport.
func (m *Manager) Transport() transport.Transport { return m.t }

// Open returns the doc for rel, reading it from disk on first open.
// Re-opening an already open rel returns the same *Doc.
func (m *Manager) Open(rel string) (*Doc, error) {
	rel, err := transport.CleanRel(rel)
	if err != nil {
		return nil, err
	}
	if d, ok := m.docs[rel]; ok {
		return d, nil
	}
	info, err := m.t.Stat(rel)
	if err != nil {
		return nil, err
	}
	if info.IsDir {
		return nil, fmt.Errorf("%s is a directory", rel)
	}
	if info.Size > MaxOpenSize {
		return nil, fmt.Errorf("%s is too large to edit (%d > %d bytes)", rel, info.Size, MaxOpenSize)
	}
	data, err := m.t.Read(rel)
	if err != nil {
		return nil, err
	}
	isImg := IsImagePath(rel)
	if !isImg && bytes.Contains(data[:min(len(data), 8192)], []byte{0}) {
		return nil, fmt.Errorf("%s looks like a binary file", rel)
	}
	// Picture previews keep an empty buffer: the bytes live on the
	// Doc for the app to decode; the editor never sees them as text.
	text := ""
	if !isImg {
		text = string(data)
	}
	var imageBytes []byte
	if isImg {
		imageBytes = data
	}
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor(rel))
	d := &Doc{
		Rel:       rel,
		Buffer:    buf,
		State:     &editor.State{Buffer: buf, Label: rel},
		uri:       m.t.RelURI(rel),
		DiskSize:  info.Size,
		DiskMod:   info.ModTime,
		IsImage:   isImg,
		ImageData: imageBytes,
	}
	m.docs[rel] = d
	m.order = append(m.order, rel)
	return d, nil
}

// Get returns an open doc by rel path.
func (m *Manager) Get(rel string) (*Doc, bool) {
	d, ok := m.docs[rel]
	return d, ok
}

// ByURI returns the open doc for a file URI.
func (m *Manager) ByURI(uri string) (*Doc, bool) {
	rel, ok := m.t.URIToRel(uri)
	if !ok {
		return nil, false
	}
	d, ok := m.docs[rel]
	return d, ok
}

// Docs returns the open docs in open order.
func (m *Manager) Docs() []*Doc {
	out := make([]*Doc, 0, len(m.order))
	for _, rel := range m.order {
		if d, ok := m.docs[rel]; ok {
			out = append(out, d)
		}
	}
	return out
}

// Close removes a doc from the registry (caller checks Modified first).
func (m *Manager) Close(rel string) {
	delete(m.docs, rel)
	for i, r := range m.order {
		if r == rel {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
}

// Save writes the doc's snapshot back through the transport and marks it
// saved. On failure the doc stays modified.
func (m *Manager) Save(d *Doc) error {
	if d.IsImage {
		return ErrImageReadOnly
	}
	snap := d.Buffer.Snapshot()
	var buf bytes.Buffer
	if _, err := snap.WriteTo(&buf); err != nil {
		return err
	}
	if err := m.t.Write(d.Rel, buf.Bytes()); err != nil {
		return err
	}
	d.Buffer.MarkSaved()
	if info, err := m.t.Stat(d.Rel); err == nil {
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
	}
	d.Conflict = false
	return nil
}

// SaveAll saves every modified doc, returning the first error (if any).
func (m *Manager) SaveAll() error {
	for _, d := range m.Docs() {
		if d.Buffer.Modified() {
			if err := m.Save(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// ReloadResult tells the polling caller what happened.
type ReloadResult int

const (
	ReloadNone     ReloadResult = iota // no external change
	Reloaded                           // buffer was clean; reloaded from disk
	ReloadConflict                     // dirty buffer + external change
	ReloadGone                         // file vanished
)

// CheckExternal stats the file; when it changed since we last read/wrote
// it, reloads a clean buffer or flags a conflict on a dirty one.
// Call on the UI thread (Buffer.Reset is a main-thread edit).
func (m *Manager) CheckExternal(d *Doc) ReloadResult {
	info, err := m.t.Stat(d.Rel)
	if err != nil {
		return ReloadGone
	}
	if info.Size == d.DiskSize && !info.ModTime.IsZero() && info.ModTime.Equal(d.DiskMod) {
		return ReloadNone
	}
	data, err := m.t.Read(d.Rel)
	if err != nil {
		return ReloadNone
	}
	if d.IsImage {
		if bytes.Equal(data, d.ImageData) {
			d.DiskSize = info.Size
			d.DiskMod = info.ModTime
			return ReloadNone
		}
		// Image previews are never modified, so an external change is
		// always a clean reload of the bytes (never a conflict).
		d.ImageData = data
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
		d.Conflict = false
		return Reloaded
	}
	if bytes.Equal(data, snapshotBytes(d)) {
		d.DiskSize = info.Size
		return ReloadNone
	}
	if d.Buffer.Modified() {
		d.Conflict = true
		return ReloadConflict
	}
	d.Buffer.Reset(string(data))
	d.Buffer.MarkSaved()
	d.DiskSize = info.Size
	d.DiskMod = info.ModTime
	d.Conflict = false
	return Reloaded
}

func snapshotBytes(d *Doc) []byte {
	var buf bytes.Buffer
	_, _ = d.Buffer.Snapshot().WriteTo(&buf)
	return buf.Bytes()
}
