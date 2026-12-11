// Package buffers owns the open documents: the mapping from project-
// relative paths to editor buffers, reading/writing through a transport,
// and detecting changes made outside the editor.
package buffers

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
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

// ErrExternalReadonly is returned when saving a doc that lives
// outside the project (T-0032③): external docs are read-only views
// of another machine location and are never written back.
var ErrExternalReadonly = errors.New("file is outside the project and read-only")

// ExtKeyPrefix marks Manager keys of external docs. A project rel
// can never contain a NUL byte, so "\x00ext:"+abs cannot collide
// with any rel; Doc.Rel holds this key for external docs (see Doc).
const ExtKeyPrefix = "\x00ext:"

// KeyForExternal is the Manager key for the external doc at abs
// (the hosting machine's absolute path form).
func KeyForExternal(abs string) string { return ExtKeyPrefix + abs }

// IsExternalKey reports whether a Manager key (a Doc.Rel) names an
// external doc.
func IsExternalKey(rel string) bool { return strings.HasPrefix(rel, ExtKeyPrefix) }

// Doc is one open file.
type Doc struct {
	Rel string // project-relative, slash-separated; for external docs the Manager key (ExtKeyPrefix+Abs)
	// Abs is the hosting machine's absolute path of an external
	// (outside-the-project) doc (T-0032③); "" for project docs.
	// External docs are read-only: never saved, never LSP-tracked,
	// never polled. The single source of truth is Abs != "" — do not
	// add a mirrored bool (the peer-field lesson).
	Abs    string
	Buffer *editor.Buffer
	State  *editor.State

	// IsImage marks a read-only picture preview: ImageData holds the
	// bytes as read through the Transport, and Buffer stays empty
	// (never modified, never saved).
	IsImage   bool
	IsBinary  bool // read-only non-image binary preview; bytes in ImageData
	ImageData []byte

	// langMu guards langOverride: the UI thread writes it on
	// language-picker override while background LSP goroutines read
	// it through LanguageID().
	langMu       sync.RWMutex
	langOverride string

	encoding docEncoding

	// savedText is the decoded (internal UTF-8/LF) text as last read
	// from or written to disk — the content baseline for the
	// save-time conflict check (CheckSaveConflict). DiskMod/DiskSize
	// alone cannot confirm content (a dirty buffer always differs
	// from disk), so the baseline must be the snapshot, not the
	// live buffer. Set at open, on every successful Save/SaveAs,
	// and on every reload; docs built by hand in tests may leave
	// it "", which the check treats as "anything differs".
	savedText string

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
	// DiagnosticCodes is parallel to Diagnostics() (same order and
	// length after SetDiagnostics/SetDiagnosticCodes alignment;
	// "" when the server sent no code). Exported because the
	// framework editor.Diagnostic has no Code field (T-0036).
	DiagnosticCodes []string
}

// URI implements lsp.DocSource (uri stored at open time).
func (d *Doc) URI() string { return d.uri }

// External reports whether this is an outside-the-project doc
// (T-0032③): read-only, never saved, never LSP-tracked or polled.
func (d *Doc) External() bool { return d.Abs != "" }

// DisplayPath is the human-readable path: the absolute path for
// external docs (Rel there is an opaque Manager key), else Rel.
func (d *Doc) DisplayPath() string {
	if d.External() {
		return d.Abs
	}
	return d.Rel
}

// SetLangOverride sets (id != "") or clears (id == "") the per-doc
// LSP languageID override. Safe concurrently with LanguageID().
func (d *Doc) SetLangOverride(id string) {
	d.langMu.Lock()
	d.langOverride = id
	d.langMu.Unlock()
}

// LangOverride returns the current per-doc languageID override (""
// for auto-detect). Safe concurrently with SetLangOverride.
func (d *Doc) LangOverride() string {
	d.langMu.RLock()
	id := d.langOverride
	d.langMu.RUnlock()
	return id
}

// LanguageID is the doc's LSP languageID: the user override when
// set, else the one derived from the path's extension (Abs for
// external docs, Rel otherwise; "" when no server serves it).
func (d *Doc) LanguageID() string {
	if ov := d.LangOverride(); ov != "" {
		return ov
	}
	if d.External() {
		return lsp.LanguageIDForPath(d.Abs)
	}
	return lsp.LanguageIDForPath(d.Rel)
}

// Snapshot implements lsp.DocSource.
func (d *Doc) Snapshot() editor.Snapshot { return d.Buffer.Snapshot() }

// Diagnostics returns the last diagnostics delivered for this doc.
func (d *Doc) Diagnostics() []editor.Diagnostic { return d.lastDiagnostics }

// SetDiagnostics replaces the doc's diagnostics (called on the UI
// thread) and defensively re-aligns DiagnosticCodes to the new
// length (pad "" / truncate).
func (d *Doc) SetDiagnostics(diags []editor.Diagnostic) {
	d.lastDiagnostics = diags
	d.SetDiagnosticCodes(d.DiagnosticCodes)
}

// SetDiagnosticCodes stores codes parallel to Diagnostics(),
// defensively aligned: short input is padded with "", long input
// truncated, nil clears to empty strings. UI thread only.
func (d *Doc) SetDiagnosticCodes(codes []string) {
	out := make([]string, len(d.lastDiagnostics))
	copy(out, codes)
	d.DiagnosticCodes = out
}

// Name is the tab label. External docs name by their absolute
// path's base, across both separators (a Windows Abs uses '\',
// a remote Abs '/'); path.Base alone would swallow a Windows path.
func (d *Doc) Name() string {
	if d.External() {
		if i := strings.LastIndexAny(d.Abs, `/\`); i >= 0 {
			return d.Abs[i+1:]
		}
		return d.Abs
	}
	return path.Base(d.Rel)
}

// Manager is the registry of open docs for one project.
// mu guards docs, order, and every Doc's disk metadata (Rel,
// DiskSize, DiskMod, encoding, savedText, Conflict, ImageData
// header) as mutated through Manager methods. Background pollers
// (FetchExternal) only ever read a snapshot taken under RLock and
// never hold mu across Transport I/O.
type Manager struct {
	mu    sync.RWMutex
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
	// An external key reaching Open (e.g. the app's jump stack
	// re-opening by Doc.Rel) resolves to the already-open external
	// doc; external docs are only ever created by OpenExternal.
	if IsExternalKey(rel) {
		m.mu.RLock()
		d, ok := m.docs[rel]
		m.mu.RUnlock()
		if ok {
			return d, nil
		}
		return nil, fmt.Errorf("%s: external document is not open", strings.TrimPrefix(rel, ExtKeyPrefix))
	}
	rel, err := transport.CleanRel(rel)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	d, ok := m.docs[rel]
	m.mu.RUnlock()
	if ok {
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
	return m.openFromBytes(rel, "", data, info.Size, info.ModTime)
}

// OpenExternal registers the read-only external doc for abs
// (T-0032③) from bytes the caller read through the transport
// (ReadAbs) — buffers stays transport-agnostic about absolute
// paths. Re-opening the same abs returns the same *Doc. The decode
// chain, binary sniff and encoding meta are the shared
// openFromBytes path, so an external GBK file reports GBK in the
// status bar exactly like a project file; it is simply never
// written back (Save refuses, pollers skip).
func (m *Manager) OpenExternal(abs string, data []byte, size int64, modtime time.Time) (*Doc, error) {
	key := KeyForExternal(abs)
	m.mu.RLock()
	d, ok := m.docs[key]
	m.mu.RUnlock()
	if ok {
		return d, nil
	}
	if size > MaxOpenSize || int64(len(data)) > MaxOpenSize {
		return nil, fmt.Errorf("%s is too large to edit (%d > %d bytes)", abs, size, MaxOpenSize)
	}
	if size == 0 {
		size = int64(len(data))
	}
	return m.openFromBytes(key, abs, data, size, modtime)
}

// openFromBytes is the shared decode/build/register tail of Open
// and OpenExternal. key is the Manager key (rel, or
// ExtKeyPrefix+abs when abs != ""); langPath drives image/binary
// classification and editor language (abs for external docs, whose
// key is opaque and extension-less to path helpers).
func (m *Manager) openFromBytes(key, abs string, data []byte, size int64, modtime time.Time) (*Doc, error) {
	langPath := key
	display := key
	if abs != "" {
		langPath = abs
		display = abs
	}
	isImg := IsImagePath(langPath)
	isBin := !isImg && IsBinaryPath(langPath)
	// A UTF-16 BOM licenses the NULs of UTF-16 text past this sniff;
	// any other NUL in the first 8 KiB still refuses as binary.
	if !isImg && !isBin && !hasUTF16BOM(data) && bytes.Contains(data[:min(len(data), 8192)], []byte{0}) {
		return nil, fmt.Errorf("%s looks like a binary file", display)
	}
	// Picture/binary previews keep an empty buffer: the bytes live on
	// the Doc for the app to decode or placeholder-show; the editor
	// never sees them as text (and can never corrupt them on save).
	// Other files decode to internal UTF-8/LF text (T-0038); the meta
	// lands on the Doc below so Save writes the same coding back
	// (external docs record the meta but Save refuses before use).
	text := ""
	var meta docEncoding
	if !isImg && !isBin {
		var ok bool
		text, meta, ok = decodeText(data)
		if !ok {
			return nil, fmt.Errorf("%s looks like a binary file", display)
		}
	}
	var previewBytes []byte
	if isImg || isBin {
		previewBytes = data
	}
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor(langPath))
	uri := m.t.RelURI(key)
	if abs != "" {
		uri = m.t.AbsURI(abs)
	}
	d := &Doc{
		Rel:       key,
		Abs:       abs,
		Buffer:    buf,
		State:     &editor.State{Buffer: buf, Label: display},
		uri:       uri,
		DiskSize:  size,
		DiskMod:   modtime,
		IsImage:   isImg,
		IsBinary:  isBin,
		ImageData: previewBytes,
		encoding:  meta,
		savedText: text,
	}
	m.mu.Lock()
	if existing, ok := m.docs[key]; ok {
		m.mu.Unlock()
		return existing, nil
	}
	m.docs[key] = d
	m.order = append(m.order, key)
	m.mu.Unlock()
	return d, nil
}

// Get returns an open doc by rel path.
func (m *Manager) Get(rel string) (*Doc, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.docs[rel]
	return d, ok
}

// ByURI returns the open doc for a file URI (project rel first,
// then an open external doc by absolute path).
func (m *Manager) ByURI(uri string) (*Doc, bool) {
	rel, ok := m.t.URIToRel(uri)
	if ok {
		m.mu.RLock()
		defer m.mu.RUnlock()
		d, ok := m.docs[rel]
		return d, ok
	}
	abs, ok := m.t.AbsFromURI(uri)
	if !ok {
		return nil, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.docs[KeyForExternal(abs)]
	return d, ok
}

// Docs returns the open docs in open order.
func (m *Manager) Docs() []*Doc {
	m.mu.RLock()
	defer m.mu.RUnlock()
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
	m.mu.Lock()
	defer m.mu.Unlock()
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
	m.mu.RLock()
	rel, enc, isExt, isImg, isBin := d.Rel, d.encoding, d.External(), d.IsImage, d.IsBinary
	m.mu.RUnlock()
	if isExt {
		return ErrExternalReadonly
	}
	if isImg || isBin {
		return ErrImageReadOnly
	}
	snap := d.Buffer.Snapshot()
	var buf bytes.Buffer
	if _, err := snap.WriteTo(&buf); err != nil {
		return err
	}
	if err := m.t.Write(rel, encodeText(buf.String(), enc)); err != nil {
		return err
	}
	d.Buffer.MarkSaved()
	info, statErr := m.t.Stat(rel)
	m.mu.Lock()
	d.savedText = buf.String()
	if statErr == nil {
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
	}
	d.Conflict = false
	m.mu.Unlock()
	return nil
}

// SaveAs writes d's encoded snapshot to newRel and re-keys d to
// newRel in place: the tab order in Manager.order is preserved,
// the old path's disk file is untouched, and d is marked saved
// with fresh disk stats. Encoding follows Save exactly (the
// doc's recorded charset/BOM/EOL). newRel is cleaned; a target
// another open doc owns is refused rather than silently
// diverging the two buffers. Same-rel is a plain Save.
func (m *Manager) SaveAs(d *Doc, newRel string) error {
	m.mu.RLock()
	oldRel, enc, isExt, isImg, isBin := d.Rel, d.encoding, d.External(), d.IsImage, d.IsBinary
	m.mu.RUnlock()
	if isExt {
		return ErrExternalReadonly
	}
	if isImg || isBin {
		return ErrImageReadOnly
	}
	newRel, err := transport.CleanRel(newRel)
	if err != nil {
		return err
	}
	if newRel == oldRel {
		return m.Save(d)
	}
	m.mu.RLock()
	_, taken := m.docs[newRel]
	m.mu.RUnlock()
	if taken {
		return fmt.Errorf("%s is already open", newRel)
	}
	snap := d.Buffer.Snapshot()
	var buf bytes.Buffer
	if _, err := snap.WriteTo(&buf); err != nil {
		return err
	}
	if err := m.t.Write(newRel, encodeText(buf.String(), enc)); err != nil {
		return err
	}
	info, statErr := m.t.Stat(newRel)
	uri := m.t.RelURI(newRel)
	m.mu.Lock()
	if _, taken := m.docs[newRel]; taken {
		m.mu.Unlock()
		return fmt.Errorf("%s is already open", newRel)
	}
	delete(m.docs, oldRel)
	m.docs[newRel] = d
	for i, rel := range m.order {
		if rel == oldRel {
			m.order[i] = newRel
			break
		}
	}
	d.Rel = newRel
	d.uri = uri
	d.State.Label = newRel
	d.Buffer.MarkSaved()
	d.savedText = buf.String()
	if statErr == nil {
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
	}
	d.Conflict = false
	m.mu.Unlock()
	return nil
}

// SaveAll saves every modified doc, returning the first error (if any). External docs are skipped silently (T-0032③).
func (m *Manager) SaveAll() error {
	for _, d := range m.Docs() {
		if d.External() {
			continue // read-only outside-project doc: never interrupts the batch
		}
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
	m.mu.RLock()
	rel, diskSize, diskMod, isExt := d.Rel, d.DiskSize, d.DiskMod, d.External()
	m.mu.RUnlock()
	if isExt {
		return ExternalSnapshot{}, false
	}
	info, err := m.t.Stat(rel)
	if err != nil {
		return ExternalSnapshot{}, false
	}
	if info.Size == diskSize && (info.ModTime.IsZero() || info.ModTime.Equal(diskMod)) {
		return ExternalSnapshot{}, false
	}
	if info.Size > MaxOpenSize {
		return ExternalSnapshot{}, false // never pull an unbounded file into RAM
	}
	data, err := m.t.Read(rel)
	if err != nil || int64(len(data)) > MaxOpenSize {
		return ExternalSnapshot{}, false
	}
	return ExternalSnapshot{Info: info, Data: data}, true
}

// ApplyExternal runs the reload/conflict judgment on a snapshot
// FetchExternal took. This is the former CheckExternal body minus
// its Stat/Read — judgment unchanged. Call on the UI thread
// (Buffer.Reset is a main-thread edit).
func (m *Manager) ApplyExternal(d *Doc, snap ExternalSnapshot) ReloadResult {
	m.mu.RLock()
	isExt, isImg, isBin, enc, imageData := d.External(), d.IsImage, d.IsBinary, d.encoding, d.ImageData
	m.mu.RUnlock()
	if isExt {
		return ReloadNone
	}
	info, data := snap.Info, snap.Data
	if isImg || isBin {
		if bytes.Equal(data, imageData) {
			m.mu.Lock()
			d.DiskSize = info.Size
			d.DiskMod = info.ModTime
			m.mu.Unlock()
			return ReloadNone
		}
		m.mu.Lock()
		d.ImageData = data
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
		d.Conflict = false
		m.mu.Unlock()
		return Reloaded
	}
	if bytes.Equal(data, encodeText(string(snapshotBytes(d)), enc)) {
		m.mu.Lock()
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
		m.mu.Unlock()
		return ReloadNone
	}
	if d.Buffer.Modified() {
		m.mu.Lock()
		d.Conflict = true
		m.mu.Unlock()
		return ReloadConflict
	}
	text, meta, ok := decodeText(data)
	if !ok {
		m.mu.Lock()
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
		m.mu.Unlock()
		return ReloadNone
	}
	m.applyReloaded(d, info, text, meta)
	return Reloaded
}

// CheckExternal stats the file; when it changed since we last read/wrote
// it, reloads a clean buffer or flags a conflict on a dirty one.
// Call on the UI thread (Buffer.Reset is a main-thread edit).
// Kept for direct callers; the app poller/watcher use
// FetchExternal+ApplyExternal so their Stat stays off the UI thread.
func (m *Manager) CheckExternal(d *Doc) ReloadResult {
	m.mu.RLock()
	rel, diskSize, diskMod, isExt := d.Rel, d.DiskSize, d.DiskMod, d.External()
	m.mu.RUnlock()
	if isExt {
		return ReloadNone
	}
	info, err := m.t.Stat(rel)
	if err != nil {
		return ReloadGone
	}
	if info.Size == diskSize && !info.ModTime.IsZero() && info.ModTime.Equal(diskMod) {
		return ReloadNone
	}
	if info.Size > MaxOpenSize {
		return ReloadNone
	}
	data, err := m.t.Read(rel)
	if err != nil || int64(len(data)) > MaxOpenSize {
		return ReloadNone
	}
	return m.ApplyExternal(d, ExternalSnapshot{Info: info, Data: data})
}

// applyReloaded lands a fresh decode of the on-disk bytes: buffer
// Reset (the editor's reload semantics — selections/scroll survive
// where valid), the incoming coding meta adopted, disk markers and
// the savedText baseline refreshed, conflict cleared. UI thread.
func (m *Manager) applyReloaded(d *Doc, info transport.Info, text string, meta docEncoding) {
	d.Buffer.Reset(text)
	d.Buffer.MarkSaved()
	m.mu.Lock()
	d.encoding = meta
	d.savedText = text
	d.DiskSize = info.Size
	d.DiskMod = info.ModTime
	d.Conflict = false
	m.mu.Unlock()
}

// SaveConflict is the save-time guard's verdict (A3/T-0080): whether
// the file on disk still matches what this doc last read or wrote.
type SaveConflict int

const (
	SaveOK      SaveConflict = iota // disk matches the doc's snapshot (or the doc is not guardable)
	SaveChanged                     // disk content changed since the snapshot (or cannot be proven unchanged)
	SaveGone                        // the file no longer exists
)

// CheckSaveConflict re-verifies d.Rel against the doc's DiskMod/
// DiskSize snapshot at save time (it does not rely on the poller
// having flagged Conflict). A size/mtime match short-circuits to
// SaveOK — the same口径 as FetchExternal, sharing its blind spot:
// a same-size edit inside one mtime tick (1s on some filesystems/
// SSH servers) with a size-preserving change is invisible here.
// When the markers disagree, the file is read back and its decoded
// text compared with savedText (the snapshot baseline, NOT the
// live buffer — a dirty buffer always differs from disk), so a
// mere touch/rewrite with identical content passes. Any other
// Stat/Read failure is treated as SaveChanged (intercept), never
// waved through: the caller still offers Overwrite, and a Reload
// attempt that cannot read fails loudly instead of discarding the
// buffer silently. External and image/binary docs are not
// guardable and report SaveOK. UI thread (it reads d.savedText).
func (m *Manager) CheckSaveConflict(d *Doc) SaveConflict {
	m.mu.RLock()
	rel, diskSize, diskMod, savedText, isExt, isImg, isBin := d.Rel, d.DiskSize, d.DiskMod, d.savedText, d.External(), d.IsImage, d.IsBinary
	m.mu.RUnlock()
	if isExt || isImg || isBin {
		return SaveOK
	}
	info, err := m.t.Stat(rel)
	if err != nil {
		if isNotExistErr(err) {
			return SaveGone
		}
		return SaveChanged
	}
	if info.Size == diskSize && (info.ModTime.IsZero() || info.ModTime.Equal(diskMod)) {
		return SaveOK
	}
	if info.Size > MaxOpenSize {
		return SaveChanged // cannot prove unchanged without an unbounded read
	}
	data, err := m.t.Read(rel)
	if err != nil {
		if isNotExistErr(err) {
			return SaveGone
		}
		return SaveChanged
	}
	if int64(len(data)) > MaxOpenSize {
		return SaveChanged
	}
	text, _, ok := decodeText(data)
	if !ok || text != savedText {
		return SaveChanged
	}
	m.mu.Lock()
	d.DiskSize = info.Size
	d.DiskMod = info.ModTime
	m.mu.Unlock()
	return SaveOK
}

// Reload discards d's buffer edits and loads the current on-disk
// version through the same decode chain as a clean external reload
// (Reset semantics: selections/scroll survive where valid, undo
// history is forgotten, the doc comes back clean with the incoming
// coding adopted). It is the save-conflict dialog's Reload branch —
// the user has already chosen to discard. UI thread.
func (m *Manager) Reload(d *Doc) error {
	m.mu.RLock()
	rel, isExt, isImg, isBin := d.Rel, d.External(), d.IsImage, d.IsBinary
	m.mu.RUnlock()
	if isExt {
		return ErrExternalReadonly
	}
	if isImg || isBin {
		return ErrImageReadOnly
	}
	info, err := m.t.Stat(rel)
	if err != nil {
		return err
	}
	if info.Size > MaxOpenSize {
		return fmt.Errorf("%s is too large to edit (%d > %d bytes)", rel, info.Size, MaxOpenSize)
	}
	data, err := m.t.Read(rel)
	if err != nil {
		return err
	}
	if int64(len(data)) > MaxOpenSize {
		return fmt.Errorf("%s is too large to edit (%d > %d bytes)", rel, len(data), MaxOpenSize)
	}
	text, meta, ok := decodeText(data)
	if !ok {
		return fmt.Errorf("%s looks like a binary file", rel)
	}
	m.applyReloaded(d, info, text, meta)
	return nil
}

// isNotExistErr recognizes a vanished file across transports: the
// local transport wraps os errors (fs.ErrNotExist), while SFTP
// status errors arrive as server text.
func isNotExistErr(err error) bool {
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "no such file") ||
		strings.Contains(low, "does not exist") ||
		strings.Contains(low, "not exist")
}

func snapshotBytes(d *Doc) []byte {
	var buf bytes.Buffer
	_, _ = d.Buffer.Snapshot().WriteTo(&buf)
	return buf.Bytes()
}
