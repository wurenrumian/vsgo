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
// 16 MiB leaves room above the app's 10 MiB large-file toast
// threshold (app watcher/openRel): files between the two open
// normally after a warning, and only the truly huge are refused.
// Transport.Read is a whole-file read — neither the transport nor
// the framework offers a streaming/progress primitive — so there is
// no honest progress bar to show for these; the toast is the whole
// policy.
const MaxOpenSize = 16 << 20 // 16 MiB

// ImageExts are the extensions opened as read-only image previews
// rather than editable text (T-0022): the bytes ride the Doc and the
// app decodes them from bytes read through the project Transport,
// never a local path, so a remote project's pictures still come from
// the remote machine.
var ImageExts = []string{
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp",
	".ico", ".tif", ".tiff", ".avif", ".heic", ".heif", ".jfif", ".jxl", ".qoi",
}

// BinaryExts are common non-image binary formats. They open as
// read-only placeholder previews (bytes on the Doc, empty buffer)
// instead of failing the open with "looks like a binary file": the
// user can see the file exists, its size, and that it is intact —
// and the editor can never corrupt it by treating it as text. The
// NUL sniff in Open still rejects unrecognized binaries without a
// known extension. Image formats take precedence: an extension in
// both lists (none today) previews as an image.
var BinaryExts = []string{
	".pdf", ".epub",
	".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".7z", ".rar",
	".exe", ".dll", ".so", ".dylib", ".bin", ".deb", ".rpm", ".msi",
	".dmg", ".pkg", ".iso", ".img", ".apk", ".jar", ".class", ".pyc", ".wasm",
	".mp3", ".wav", ".ogg", ".flac", ".m4a", ".aac",
	".mp4", ".mov", ".mkv", ".webm", ".avi",
	".ttf", ".otf", ".woff", ".woff2", ".eot",
}

// IsBinaryPath reports whether rel names a known non-image binary
// format that opens as a read-only placeholder preview.
func IsBinaryPath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	for _, e := range BinaryExts {
		if ext == e {
			return true
		}
	}
	return false
}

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
	IsBinary  bool // read-only non-image binary preview; bytes in ImageData
	ImageData []byte

	// EncodingLabel/EOL describe the file's remembered on-disk coding
	// (T-0038, see encoding.go): "UTF-8", "UTF-8 BOM", "UTF-16 LE BOM",
	// "GBK", "Windows-1252", … and LF/CRLF. Set by Open/ApplyExternal;
	// zero on a doc that never came from disk (UTF-8/LF default).
	// The authoritative coding for Save is the encoding meta.
	EncodingLabel string
	EOL           EOLKind
	encoding      docEncoding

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
	// This Stat is the open path's one Stat: its Size gates
	// MaxOpenSize here and lands on the Doc as DiskSize, which the
	// app's large-file toast reads — no second Stat for that.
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
	isBin := !isImg && IsBinaryPath(rel)
	// A UTF-16 BOM licenses the NULs of UTF-16 text past this sniff;
	// any other NUL in the first 8 KiB still refuses as binary.
	if !isImg && !isBin && !hasUTF16BOM(data) && bytes.Contains(data[:min(len(data), 8192)], []byte{0}) {
		return nil, fmt.Errorf("%s looks like a binary file", rel)
	}
	// Picture/binary previews keep an empty buffer: the bytes live on
	// the Doc for the app to decode or placeholder-show; the editor
	// never sees them as text (and can never corrupt them on save).
	// Other files decode to internal UTF-8/LF text (T-0038); the meta
	// lands on the Doc below so Save writes the same coding back.
	text := ""
	var meta docEncoding
	if !isImg && !isBin {
		var ok bool
		text, meta, ok = decodeText(data)
		if !ok {
			return nil, fmt.Errorf("%s looks like a binary file", rel)
		}
	}
	var previewBytes []byte
	if isImg || isBin {
		previewBytes = data
	}
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor(rel))
	d := &Doc{
		Rel:           rel,
		Buffer:        buf,
		State:         &editor.State{Buffer: buf, Label: rel},
		uri:           m.t.RelURI(rel),
		DiskSize:      info.Size,
		DiskMod:       info.ModTime,
		IsImage:       isImg,
		IsBinary:      isBin,
		ImageData:     previewBytes,
		EncodingLabel: meta.label(),
		EOL:           meta.eol,
		encoding:      meta,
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
	if d.IsImage || d.IsBinary {
		return ErrImageReadOnly
	}
	snap := d.Buffer.Snapshot()
	var buf bytes.Buffer
	if _, err := snap.WriteTo(&buf); err != nil {
		return err
	}
	// 保码回写 (T-0038): the snapshot is internal UTF-8/LF; encode it
	// back in the coding the file was read with (charset, BOM, EOL).
	if err := m.t.Write(d.Rel, encodeText(string(buf.Bytes()), d.encoding)); err != nil {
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

// ExternalSnapshot is one background fetch of a doc's on-disk state:
// the single Stat of the round plus, when it disagrees with what we
// last read or wrote, the file's bytes. Splitting fetch from apply
// is what lets the app poll off the UI thread with exactly one Stat
// per file per round (the old poller Stat-ed to detect, then
// CheckExternal Stat-ed again on the UI thread to reload).
type ExternalSnapshot struct {
	Info transport.Info
	Data []byte
}

// FetchExternal stats d.Rel (the round's only Stat for this file)
// and, when size/mtime say it changed since we last read or wrote
// it, reads its bytes. ok is false when unchanged (or vanished:
// the poller simply retries next round, as it always has).
// Safe off the UI thread: it only reads d.DiskSize/DiskMod.
func (m *Manager) FetchExternal(d *Doc) (ExternalSnapshot, bool) {
	info, err := m.t.Stat(d.Rel)
	if err != nil {
		return ExternalSnapshot{}, false
	}
	if info.Size == d.DiskSize && (info.ModTime.IsZero() || info.ModTime.Equal(d.DiskMod)) {
		return ExternalSnapshot{}, false
	}
	data, err := m.t.Read(d.Rel)
	if err != nil {
		return ExternalSnapshot{}, false
	}
	return ExternalSnapshot{Info: info, Data: data}, true
}

// ApplyExternal runs the reload/conflict judgment on a snapshot
// FetchExternal took. This is the former CheckExternal body minus
// its Stat/Read — judgment unchanged. Call on the UI thread
// (Buffer.Reset is a main-thread edit).
func (m *Manager) ApplyExternal(d *Doc, snap ExternalSnapshot) ReloadResult {
	info, data := snap.Info, snap.Data
	if d.IsImage || d.IsBinary {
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
	// "Unchanged" compares on-disk bytes: re-encode the snapshot in
	// the doc's remembered coding, so a GBK/CRLF/UTF-16 file the
	// buffer still matches is not mistaken for an external change
	// (which would reload it clean — or false-conflict it dirty).
	if bytes.Equal(data, encodeText(string(snapshotBytes(d)), d.encoding)) {
		d.DiskSize = info.Size
		return ReloadNone
	}
	if d.Buffer.Modified() {
		// Conflict: buffer and its coding meta stay exactly as-is;
		// the incoming coding is only adopted on a clean reload.
		d.Conflict = true
		return ReloadConflict
	}
	text, meta, ok := decodeText(data)
	if !ok {
		// Undecodable (truncated UTF-16): leave the buffer alone and
		// accept the disk markers so the poller does not spin on it.
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
		return ReloadNone
	}
	d.Buffer.Reset(text)
	d.encoding = meta
	d.EncodingLabel = meta.label()
	d.EOL = meta.eol
	d.Buffer.MarkSaved()
	d.DiskSize = info.Size
	d.DiskMod = info.ModTime
	d.Conflict = false
	return Reloaded
}

// CheckExternal stats the file; when it changed since we last read/wrote
// it, reloads a clean buffer or flags a conflict on a dirty one.
// Call on the UI thread (Buffer.Reset is a main-thread edit).
// Kept for direct callers; the app poller/watcher use
// FetchExternal+ApplyExternal so their Stat stays off the UI thread.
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
	return m.ApplyExternal(d, ExternalSnapshot{Info: info, Data: data})
}

func snapshotBytes(d *Doc) []byte {
	var buf bytes.Buffer
	_, _ = d.Buffer.Snapshot().WriteTo(&buf)
	return buf.Bytes()
}
