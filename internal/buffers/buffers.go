// Package buffers owns open documents: rel -> Doc via a transport,
// plus external-change detection. Buffer text is internal UTF-8/LF.
package buffers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/langid"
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
	return slices.Contains(BinaryExts, ext)
}

func IsImagePath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	return slices.Contains(ImageExts, ext)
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
	IsBinary  bool // read-only non-image binary preview; raw bytes are not retained
	ImageData []byte
	// Truncated: large-file preview (first MaxPreviewSize bytes only);
	// read-only, never saved or polled.
	Truncated bool

	langMu       sync.RWMutex
	langOverride string

	encoding docEncoding

	// savedHash/savedLen fingerprint the last read or written content for
	// conflict and binary-reload checks without retaining a duplicate copy.
	savedHash [sha256.Size]byte
	savedLen  int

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
		return langid.ForPath(d.Abs)
	}
	return langid.ForPath(d.Rel)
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
			size := max(int64(len(data)), info.Size)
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
	var savedHash [sha256.Size]byte
	var savedLen int
	if isImg {
		previewBytes = data
		savedHash, savedLen = bytesDigest(data)
	} else if isBin {
		savedHash, savedLen = bytesDigest(data)
	} else {
		savedHash, savedLen = stringDigest(text)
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
		savedHash: savedHash,
		savedLen:  savedLen,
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
	return m.SaveContext(context.Background(), d)
}

// SaveWrite carries the written snapshot and disk stat from WriteSaveContext
// so FinishSave can mark the buffer clean on the UI thread.
type SaveWrite struct {
	ver     uint64
	hash    [sha256.Size]byte
	n       int
	info    transport.Info
	hasInfo bool
}

// WriteSaveContext writes d's current snapshot over Transport off the UI thread;
// pair with FinishSave on the UI thread.
func (m *Manager) WriteSaveContext(ctx context.Context, d *Doc) (SaveWrite, error) {
	m.mu.RLock()
	rel, enc, isExt, isImg, isBin, truncated := d.Rel, d.encoding, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt {
		return SaveWrite{}, ErrExternalReadonly
	}
	if IsUntitledKey(rel) {
		return SaveWrite{}, ErrUntitledSave
	}
	if isImg || isBin {
		return SaveWrite{}, ErrImageReadOnly
	}
	if truncated {
		return SaveWrite{}, ErrTruncatedReadOnly
	}
	snap := d.Buffer.Snapshot()
	ver := snap.Version()
	var buf bytes.Buffer
	buf.Grow(snap.Len())
	if _, err := snap.WriteTo(&buf); err != nil {
		return SaveWrite{}, err
	}
	if err := m.t.Write(ctx, rel, encodeText(buf.String(), enc)); err != nil {
		return SaveWrite{}, err
	}
	hash, n := bytesDigest(buf.Bytes())
	info, statErr := m.t.Stat(ctx, rel)
	return SaveWrite{ver: ver, hash: hash, n: n, info: info, hasInfo: statErr == nil}, nil
}

// FinishSave records a completed save on the UI thread, only clearing the
// modified flag when no newer edits landed while the write was in flight.
func (m *Manager) FinishSave(d *Doc, w SaveWrite) {
	if d.Buffer.Version() == w.ver {
		d.Buffer.MarkSaved()
	}
	m.mu.Lock()
	d.savedHash = w.hash
	d.savedLen = w.n
	if w.hasInfo {
		d.DiskSize = w.info.Size
		d.DiskMod = w.info.ModTime
	}
	d.Conflict = false
	m.mu.Unlock()
}

// SaveContext writes d and updates its saved state; off-UI callers should
// prefer WriteSaveContext + FinishSave on the UI thread.
func (m *Manager) SaveContext(ctx context.Context, d *Doc) error {
	w, err := m.WriteSaveContext(ctx, d)
	if err != nil {
		return err
	}
	m.FinishSave(d, w)
	return nil
}

// SaveAsWrite carries the written snapshot and target stat before the
// manager re-keys the doc on the UI thread.
type SaveAsWrite struct {
	ver     uint64
	hash    [sha256.Size]byte
	n       int
	info    transport.Info
	hasInfo bool
}

// saveAsTarget validates doc state and the cleaned target path.
func (m *Manager) saveAsTarget(d *Doc, newRel string) (oldRel string, enc docEncoding, clean string, err error) {
	m.mu.RLock()
	oldRel, enc = d.Rel, d.encoding
	isExt, isImg, isBin, truncated := d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt {
		return "", docEncoding{}, "", ErrExternalReadonly
	}
	if isImg || isBin {
		return "", docEncoding{}, "", ErrImageReadOnly
	}
	if truncated {
		return "", docEncoding{}, "", ErrTruncatedReadOnly
	}
	clean, err = transport.CleanRel(newRel)
	if err != nil {
		return "", docEncoding{}, "", err
	}
	if IsUntitledKey(clean) {
		return "", docEncoding{}, "", fmt.Errorf("%s: untitled keys are not file paths", clean)
	}
	return oldRel, enc, clean, nil
}

// WriteAsContext writes d's snapshot to newRel off the UI thread without
// re-keying the opened doc; pair with FinishSaveAs on the UI thread.
func (m *Manager) WriteAsContext(ctx context.Context, d *Doc, newRel string) (SaveAsWrite, error) {
	oldRel, enc, clean, err := m.saveAsTarget(d, newRel)
	if err != nil {
		return SaveAsWrite{}, err
	}
	m.mu.RLock()
	cur, open := m.docs[oldRel]
	_, taken := m.docs[clean]
	m.mu.RUnlock()
	if !open || cur != d {
		return SaveAsWrite{}, fmt.Errorf("%s is no longer open", oldRel)
	}
	if clean == oldRel {
		return SaveAsWrite{}, fmt.Errorf("%s: save as target is the current path", clean)
	}
	if taken {
		return SaveAsWrite{}, fmt.Errorf("%s is already open", clean)
	}
	snap := d.Buffer.Snapshot()
	ver := snap.Version()
	var buf bytes.Buffer
	buf.Grow(snap.Len())
	if _, err := snap.WriteTo(&buf); err != nil {
		return SaveAsWrite{}, err
	}
	if err := m.t.Write(ctx, clean, encodeText(buf.String(), enc)); err != nil {
		return SaveAsWrite{}, err
	}
	hash, n := bytesDigest(buf.Bytes())
	info, statErr := m.t.Stat(ctx, clean)
	return SaveAsWrite{ver: ver, hash: hash, n: n, info: info, hasInfo: statErr == nil}, nil
}

// FinishSaveAs re-keys d to newRel in place (order preserved, old file
// untouched) using the bytes already written by WriteAsContext.
func (m *Manager) FinishSaveAs(d *Doc, newRel string, w SaveAsWrite) error {
	newRel, err := transport.CleanRel(newRel)
	if err != nil {
		return err
	}
	m.mu.Lock()
	oldRel := d.Rel
	cur, open := m.docs[oldRel]
	if !open || cur != d {
		m.mu.Unlock()
		return fmt.Errorf("%s is no longer open", oldRel)
	}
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
	uri := m.t.RelURI(newRel)
	d.Rel = newRel
	d.uri = uri
	if d.State != nil {
		d.State.Label = newRel
	}
	if d.Buffer.Version() == w.ver {
		d.Buffer.MarkSaved()
	}
	d.savedHash = w.hash
	d.savedLen = w.n
	if w.hasInfo {
		d.DiskSize = w.info.Size
		d.DiskMod = w.info.ModTime
	}
	d.Conflict = false
	m.mu.Unlock()
	return nil
}

// SaveAs re-keys d to newRel in place (order preserved, old file
// untouched); a target another open doc owns is refused.
func (m *Manager) SaveAs(d *Doc, newRel string) error {
	oldRel, _, clean, err := m.saveAsTarget(d, newRel)
	if err != nil {
		return err
	}
	if clean == oldRel {
		return m.Save(d)
	}
	w, err := m.WriteAsContext(context.Background(), d, clean)
	if err != nil {
		return err
	}
	return m.FinishSaveAs(d, clean, w)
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
