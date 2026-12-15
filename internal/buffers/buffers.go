// Package buffers owns open documents: rel -> Doc via a transport,
// plus external-change detection. Buffer text is internal UTF-8/LF.
package buffers

import (
	"bytes"
	"context"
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

// MaxOpenSize caps editable opens (whole-file reads, no streaming).
// Files above it open as read-only previews (see preview.go).
const MaxOpenSize = 16 << 20 // 16 MiB

// MaxPreviewSize bounds a large-file preview read.
const MaxPreviewSize = 2 << 20 // 2 MiB

// ErrTooLarge: file exceeds MaxOpenSize (preview path may still apply).
var ErrTooLarge = errors.New("file is too large to edit")

// ErrTruncatedReadOnly: saving a truncated preview would lose data.
var ErrTruncatedReadOnly = errors.New("truncated preview is read-only")

// ImageExts open as read-only previews (bytes via Transport, never a local path).
var ImageExts = []string{
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp",
	".ico", ".tif", ".tiff", ".avif", ".heic", ".heif", ".jfif", ".jxl", ".qoi",
}

// BinaryExts open as read-only placeholders; unknown binaries still
// fail the NUL sniff in Open. Images take precedence over binaries.
var BinaryExts = []string{
	".pdf", ".epub",
	".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".7z", ".rar",
	".exe", ".dll", ".so", ".dylib", ".bin", ".deb", ".rpm", ".msi",
	".dmg", ".pkg", ".iso", ".img", ".apk", ".jar", ".class", ".pyc", ".wasm",
	".mp3", ".wav", ".ogg", ".flac", ".m4a", ".aac",
	".mp4", ".mov", ".mkv", ".webm", ".avi",
	".ttf", ".otf", ".woff", ".woff2", ".eot",
}

func IsBinaryPath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	for _, e := range BinaryExts {
		if ext == e {
			return true
		}
	}
	return false
}

func IsImagePath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	for _, e := range ImageExts {
		if ext == e {
			return true
		}
	}
	return false
}

// ErrImageReadOnly: saving an image/binary preview.
var ErrImageReadOnly = errors.New("binary file, read-only preview")

// ErrExternalReadonly: saving an outside-project doc (never written back).
var ErrExternalReadonly = errors.New("file is outside the project and read-only")

// ExtKeyPrefix: external Manager keys; NUL cannot occur in a rel path.
const ExtKeyPrefix = "\x00ext:"

func KeyForExternal(abs string) string { return ExtKeyPrefix + abs }

func IsExternalKey(rel string) bool { return strings.HasPrefix(rel, ExtKeyPrefix) }

// UntitledKeyPrefix: synthetic Manager keys for unsaved drafts; never a disk path.
const UntitledKeyPrefix = "untitled:"

func IsUntitledKey(rel string) bool { return strings.HasPrefix(rel, UntitledKeyPrefix) }

// ErrUntitledSave: Save on a draft with no file; use SaveAs.
var ErrUntitledSave = errors.New("untitled document has no file (save with Save As)")

// Untitled reports a synthetic draft doc.
func (d *Doc) Untitled() bool { return IsUntitledKey(d.Rel) }

func untitledName(rel string) string {
	return "Untitled-" + strings.TrimPrefix(rel, UntitledKeyPrefix)
}

type Doc struct {
	Rel string // project-relative, slash-separated; for external docs the Manager key (ExtKeyPrefix+Abs)
	// Abs: external doc's hosting-machine path ("" = project doc).
	// External docs are read-only; Abs != "" is the only marker.
	Abs    string
	Buffer *editor.Buffer
	State  *editor.State

	// IsImage: read-only preview; ImageData holds bytes, Buffer empty.
	IsImage   bool
	IsBinary  bool // read-only non-image binary preview; bytes in ImageData
	ImageData []byte
	// Truncated: large-file preview (first MaxPreviewSize bytes only);
	// read-only, never saved or polled.
	Truncated bool

	langMu       sync.RWMutex
	langOverride string

	encoding docEncoding

	// savedText: decoded text as last read/written — the CheckSaveConflict
	// baseline (live buffer always differs when dirty, so it cannot serve).
	savedText string

	uri string

	DiskMod  time.Time
	DiskSize int64
	// Conflict: disk changed while buffer has unsaved edits.
	Conflict bool

	Transient bool

	lastDiagnostics []editor.Diagnostic
	// DiagnosticCodes parallel to Diagnostics ("" = server sent no code).
	DiagnosticCodes []string
}

func (d *Doc) URI() string { return d.uri }

// External reports an outside-project doc (read-only, never polled/saved).
func (d *Doc) External() bool { return d.Abs != "" }

func (d *Doc) DisplayPath() string {
	if d.Untitled() {
		return untitledName(d.Rel)
	}
	if d.External() {
		return d.Abs
	}
	return d.Rel
}

func (d *Doc) SetLangOverride(id string) {
	d.langMu.Lock()
	d.langOverride = id
	d.langMu.Unlock()
}

func (d *Doc) LangOverride() string {
	d.langMu.RLock()
	id := d.langOverride
	d.langMu.RUnlock()
	return id
}

// LanguageID: user override, else extension-derived ("" if unserved).
func (d *Doc) LanguageID() string {
	if ov := d.LangOverride(); ov != "" {
		return ov
	}
	if d.Untitled() {
		return ""
	}
	if d.External() {
		return lsp.LanguageIDForPath(d.Abs)
	}
	return lsp.LanguageIDForPath(d.Rel)
}

func (d *Doc) Snapshot() editor.Snapshot { return d.Buffer.Snapshot() }

func (d *Doc) Diagnostics() []editor.Diagnostic { return d.lastDiagnostics }

// SetDiagnostics replaces diagnostics (UI thread), re-aligning codes.
func (d *Doc) SetDiagnostics(diags []editor.Diagnostic) {
	d.lastDiagnostics = diags
	d.SetDiagnosticCodes(d.DiagnosticCodes)
}

func (d *Doc) SetDiagnosticCodes(codes []string) {
	out := make([]string, len(d.lastDiagnostics))
	copy(out, codes)
	d.DiagnosticCodes = out
}

// Name is the tab label; external names span both path separators.
func (d *Doc) Name() string {
	if d.Untitled() {
		return untitledName(d.Rel)
	}
	if d.External() {
		if i := strings.LastIndexAny(d.Abs, `/\`); i >= 0 {
			return d.Abs[i+1:]
		}
		return d.Abs
	}
	return path.Base(d.Rel)
}

// Manager guards docs/order and Doc disk metadata with RWMutex.
// mu is never held across Transport I/O; pollers snapshot under RLock.
type Manager struct {
	mu    sync.RWMutex
	t     transport.Transport
	docs  map[string]*Doc // by rel
	order []string        // open order of rels
}

func NewManager(t transport.Transport) *Manager {
	return &Manager{t: t, docs: map[string]*Doc{}}
}

func (m *Manager) Transport() transport.Transport { return m.t }

type infoReader interface {
	ReadWithInfo(ctx context.Context, rel string, maxBytes int64) ([]byte, transport.Info, error)
}

// FetchFile reads rel and its stat metadata off the UI thread, using
// single-open ReadWithInfo on transports that support it (e.g. SSH).
func (m *Manager) FetchFile(ctx context.Context, rel string) ([]byte, transport.Info, error) {
	clean, err := transport.CleanRel(rel)
	if err != nil {
		return nil, transport.Info{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if r, ok := m.t.(infoReader); ok {
		data, info, err := r.ReadWithInfo(ctx, clean, MaxOpenSize)
		if err != nil {
			return nil, transport.Info{}, err
		}
		if info.IsDir {
			return nil, info, fmt.Errorf("%s is a directory", clean)
		}
		if info.Size > MaxOpenSize || int64(len(data)) > MaxOpenSize {
			size := info.Size
			if int64(len(data)) > size {
				size = int64(len(data))
			}
			return nil, info, fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, clean, size, MaxOpenSize)
		}
		return data, info, nil
	}
	info, err := m.t.Stat(ctx, clean)
	if err != nil {
		return nil, transport.Info{}, err
	}
	if info.IsDir {
		return nil, info, fmt.Errorf("%s is a directory", clean)
	}
	if info.Size > MaxOpenSize {
		return nil, info, fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, clean, info.Size, MaxOpenSize)
	}
	data, err := m.t.Read(ctx, clean)
	if err != nil {
		return nil, info, err
	}
	return data, info, nil
}

// OpenPreloaded registers a project doc from bytes already fetched off
// the UI thread, returning an existing Doc if rel was opened concurrently.
func (m *Manager) OpenPreloaded(rel string, data []byte, info transport.Info) (*Doc, error) {
	clean, err := transport.CleanRel(rel)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	d, ok := m.docs[clean]
	m.mu.RUnlock()
	if ok {
		return d, nil
	}
	if info.IsDir {
		return nil, fmt.Errorf("%s is a directory", clean)
	}
	if info.Size > MaxOpenSize || int64(len(data)) > MaxOpenSize {
		return nil, fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, clean, info.Size, MaxOpenSize)
	}
	return m.openFromBytes(clean, "", data, info.Size, info.ModTime)
}

// Open returns the doc for rel, reading it on first open.
func (m *Manager) Open(rel string) (*Doc, error) {
	// External keys resolve to the already-open external doc here.
	if IsExternalKey(rel) {
		m.mu.RLock()
		d, ok := m.docs[rel]
		m.mu.RUnlock()
		if ok {
			return d, nil
		}
		return nil, fmt.Errorf("%s: external document is not open", strings.TrimPrefix(rel, ExtKeyPrefix))
	}
	if IsUntitledKey(rel) {
		m.mu.RLock()
		d, ok := m.docs[rel]
		m.mu.RUnlock()
		if ok {
			return d, nil
		}
		return nil, fmt.Errorf("%s: untitled document is not open", untitledName(rel))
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
	data, info, err := m.FetchFile(context.Background(), rel)
	if err != nil {
		return nil, err
	}
	return m.openFromBytes(rel, "", data, info.Size, info.ModTime)
}

// OpenExternal registers a read-only external doc from caller-read
// bytes (shared decode path); Save refuses and pollers skip it.
func (m *Manager) OpenExternal(abs string, data []byte, size int64, modtime time.Time) (*Doc, error) {
	key := KeyForExternal(abs)
	m.mu.RLock()
	d, ok := m.docs[key]
	m.mu.RUnlock()
	if ok {
		return d, nil
	}
	if size > MaxOpenSize || int64(len(data)) > MaxOpenSize {
		return nil, fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, abs, size, MaxOpenSize)
	}
	if size == 0 {
		size = int64(len(data))
	}
	return m.openFromBytes(key, abs, data, size, modtime)
}

// openFromBytes is the shared decode/build/register tail of Open/OpenExternal.
func (m *Manager) openFromBytes(key, abs string, data []byte, size int64, modtime time.Time) (*Doc, error) {
	langPath := key
	display := key
	if abs != "" {
		langPath = abs
		display = abs
	}
	isImg := IsImagePath(langPath)
	isBin := !isImg && IsBinaryPath(langPath)
	// A UTF-16 BOM licenses NULs past the binary sniff.
	if !isImg && !isBin && !hasUTF16BOM(data) && bytes.Contains(data[:min(len(data), 8192)], []byte{0}) {
		return nil, fmt.Errorf("%s looks like a binary file", display)
	}
	// Previews keep an empty buffer (bytes on Doc); other files decode
	// to UTF-8/LF and Save writes the recorded coding back.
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
	buf.SetLanguage(SyntaxLanguageForText(langPath, text))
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

func (m *Manager) Get(rel string) (*Doc, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.docs[rel]
	return d, ok
}

// ByURI returns the doc for a URI (project rel first, then external abs).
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

// Rekey moves a project doc to newRel in place: the same Doc, Buffer
// and State (text, undo, cursor, scroll, diagnostics, language
// override) survive; only the registry key, Rel, URI and label
// change. The caller has already renamed the file on disk, so no
// I/O happens here and DiskMod/DiskSize stay valid.
func (m *Manager) Rekey(oldRel, newRel string) (*Doc, error) {
	if IsExternalKey(oldRel) || IsUntitledKey(oldRel) {
		return nil, fmt.Errorf("%s: not a project file", oldRel)
	}
	if IsExternalKey(newRel) || IsUntitledKey(newRel) {
		return nil, fmt.Errorf("%s: not a project file path", newRel)
	}
	clean, err := transport.CleanRel(newRel)
	if err != nil {
		return nil, err
	}
	if clean == "." || clean == "" {
		return nil, fmt.Errorf("%s: not a file path", newRel)
	}
	if IsImagePath(clean) != IsImagePath(oldRel) || IsBinaryPath(clean) != IsBinaryPath(oldRel) {
		return nil, fmt.Errorf("%s: cannot rename between text and preview files", clean)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.docs[oldRel]
	if !ok {
		return nil, fmt.Errorf("%s is not open", oldRel)
	}
	if clean == oldRel {
		return d, nil
	}
	if _, taken := m.docs[clean]; taken {
		return nil, fmt.Errorf("%s is already open", clean)
	}
	uri := m.t.RelURI(clean)
	delete(m.docs, oldRel)
	m.docs[clean] = d
	for i, rel := range m.order {
		if rel == oldRel {
			m.order[i] = clean
			break
		}
	}
	d.Rel = clean
	d.uri = uri
	if d.State != nil {
		d.State.Label = clean
	}
	if d.Buffer != nil && d.LangOverride() == "" {
		d.Buffer.SetLanguage(SyntaxLanguageFor(clean))
	}
	return d, nil
}

func (m *Manager) Save(d *Doc) error {
	m.mu.RLock()
	rel, enc, isExt, isImg, isBin, truncated := d.Rel, d.encoding, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt {
		return ErrExternalReadonly
	}
	if IsUntitledKey(rel) {
		return ErrUntitledSave
	}
	if isImg || isBin {
		return ErrImageReadOnly
	}
	if truncated {
		return ErrTruncatedReadOnly
	}
	snap := d.Buffer.Snapshot()
	var buf bytes.Buffer
	if _, err := snap.WriteTo(&buf); err != nil {
		return err
	}
	if err := m.t.Write(context.Background(), rel, encodeText(buf.String(), enc)); err != nil {
		return err
	}
	d.Buffer.MarkSaved()
	info, statErr := m.t.Stat(context.Background(), rel)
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

// SaveAs re-keys d to newRel in place (order preserved, old file
// untouched); a target another open doc owns is refused.
func (m *Manager) SaveAs(d *Doc, newRel string) error {
	m.mu.RLock()
	oldRel, enc, isExt, isImg, isBin, truncated := d.Rel, d.encoding, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt {
		return ErrExternalReadonly
	}
	if isImg || isBin {
		return ErrImageReadOnly
	}
	if truncated {
		return ErrTruncatedReadOnly
	}
	newRel, err := transport.CleanRel(newRel)
	if err != nil {
		return err
	}
	if IsUntitledKey(newRel) {
		return fmt.Errorf("%s: untitled keys are not file paths", newRel)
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
	if err := m.t.Write(context.Background(), newRel, encodeText(buf.String(), enc)); err != nil {
		return err
	}
	info, statErr := m.t.Stat(context.Background(), newRel)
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

// SaveAll saves modified docs, first error wins; external docs skipped.
func (m *Manager) SaveAll() error {
	for _, d := range m.Docs() {
		if d.External() {
			continue // read-only outside-project doc: never interrupts the batch
		}
		if d.Untitled() || d.Truncated {
			continue // no disk home / read-only preview: never interrupts the batch
		}
		if d.Buffer.Modified() {
			if err := m.Save(d); err != nil {
				return err
			}
		}
	}
	return nil
}

type ReloadResult int

const (
	ReloadNone     ReloadResult = iota // no external change
	Reloaded                           // buffer was clean; reloaded from disk
	ReloadConflict                     // dirty buffer + external change
	ReloadGone                         // file vanished
)

// ExternalSnapshot: one Stat plus bytes when changed — fetch/apply
// split so polling runs off the UI thread with one Stat per file.
type ExternalSnapshot struct {
	Info transport.Info
	Data []byte
}

// FetchExternal does the round's only Stat (and Read if changed);
// safe off UI thread (reads only DiskSize/DiskMod under RLock).
func (m *Manager) FetchExternal(d *Doc) (ExternalSnapshot, bool) {
	return m.FetchExternalCtx(context.Background(), d)
}

// FetchExternalCtx is FetchExternal with caller cancellation.
func (m *Manager) FetchExternalCtx(ctx context.Context, d *Doc) (ExternalSnapshot, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return ExternalSnapshot{}, false
	}
	m.mu.RLock()
	rel, diskSize, diskMod, isExt, truncated := d.Rel, d.DiskSize, d.DiskMod, d.External(), d.Truncated
	m.mu.RUnlock()
	if isExt {
		return ExternalSnapshot{}, false
	}
	if IsUntitledKey(rel) || truncated {
		return ExternalSnapshot{}, false
	}
	info, err := m.t.Stat(ctx, rel)
	if err != nil {
		return ExternalSnapshot{}, false
	}
	if info.Size == diskSize && (info.ModTime.IsZero() || info.ModTime.Equal(diskMod)) {
		return ExternalSnapshot{}, false
	}
	if info.Size > MaxOpenSize {
		return ExternalSnapshot{}, false // never pull an unbounded file into RAM
	}
	data, err := m.t.Read(ctx, rel)
	if err != nil || int64(len(data)) > MaxOpenSize {
		return ExternalSnapshot{}, false
	}
	return ExternalSnapshot{Info: info, Data: data}, true
}

// ApplyExternal judges a fetched snapshot. UI thread (Buffer.Reset).
func (m *Manager) ApplyExternal(d *Doc, snap ExternalSnapshot) ReloadResult {
	m.mu.RLock()
	isExt, isImg, isBin, truncated, enc, imageData := d.External(), d.IsImage, d.IsBinary, d.Truncated, d.encoding, d.ImageData
	m.mu.RUnlock()
	if isExt {
		return ReloadNone
	}
	if IsUntitledKey(d.Rel) || truncated {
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

// CheckExternal stats and reloads clean / flags dirty. UI thread;
// pollers prefer FetchExternal+ApplyExternal (Stat off UI thread).
func (m *Manager) CheckExternal(d *Doc) ReloadResult {
	m.mu.RLock()
	rel, diskSize, diskMod, isExt, truncated := d.Rel, d.DiskSize, d.DiskMod, d.External(), d.Truncated
	m.mu.RUnlock()
	if isExt {
		return ReloadNone
	}
	if IsUntitledKey(rel) || truncated {
		return ReloadNone
	}
	info, err := m.t.Stat(context.Background(), rel)
	if err != nil {
		return ReloadGone
	}
	if info.Size == diskSize && !info.ModTime.IsZero() && info.ModTime.Equal(diskMod) {
		return ReloadNone
	}
	if info.Size > MaxOpenSize {
		return ReloadNone
	}
	data, err := m.t.Read(context.Background(), rel)
	if err != nil || int64(len(data)) > MaxOpenSize {
		return ReloadNone
	}
	return m.ApplyExternal(d, ExternalSnapshot{Info: info, Data: data})
}

// applyReloaded lands a fresh decode (Reset, adopt coding, refresh baseline). UI thread.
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

// SaveConflict is the save-time guard verdict (see CheckSaveConflict).
type SaveConflict int

const (
	SaveOK      SaveConflict = iota // disk matches the doc's snapshot (or the doc is not guardable)
	SaveChanged                     // disk content changed since the snapshot (or cannot be proven unchanged)
	SaveGone                        // the file no longer exists
)

// CheckSaveConflict (UI thread): size/mtime match => SaveOK (a same-size
// edit in one mtime tick is invisible); else decoded disk text vs savedText.
// Stat/Read failure => SaveChanged; external/image/binary => SaveOK.
func (m *Manager) CheckSaveConflict(d *Doc) SaveConflict {
	m.mu.RLock()
	rel, diskSize, diskMod, savedText, isExt, isImg, isBin, truncated := d.Rel, d.DiskSize, d.DiskMod, d.savedText, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt || isImg || isBin || truncated {
		return SaveOK
	}
	if IsUntitledKey(rel) {
		return SaveOK
	}
	info, err := m.t.Stat(context.Background(), rel)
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
	data, err := m.t.Read(context.Background(), rel)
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

// Reload discards edits and loads disk via the shared decode chain. UI thread.
func (m *Manager) Reload(d *Doc) error {
	m.mu.RLock()
	rel, isExt, isImg, isBin, truncated := d.Rel, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt {
		return ErrExternalReadonly
	}
	if IsUntitledKey(rel) {
		return ErrUntitledSave
	}
	if isImg || isBin {
		return ErrImageReadOnly
	}
	if truncated {
		return ErrTruncatedReadOnly
	}
	info, err := m.t.Stat(context.Background(), rel)
	if err != nil {
		return err
	}
	if info.Size > MaxOpenSize {
		return fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, rel, info.Size, MaxOpenSize)
	}
	data, err := m.t.Read(context.Background(), rel)
	if err != nil {
		return err
	}
	if int64(len(data)) > MaxOpenSize {
		return fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, rel, len(data), MaxOpenSize)
	}
	text, meta, ok := decodeText(data)
	if !ok {
		return fmt.Errorf("%s looks like a binary file", rel)
	}
	m.applyReloaded(d, info, text, meta)
	return nil
}

// isNotExistErr recognizes vanished files across transports (SFTP text included).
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
