package buffers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"vsgo/internal/transport"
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

func bytesDigest(b []byte) ([sha256.Size]byte, int) {
	return sha256.Sum256(b), len(b)
}

func stringDigest(s string) ([sha256.Size]byte, int) {
	h := sha256.New()
	_, _ = io.WriteString(h, s)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return sum, len(s)
}

func digestMatches(sum [sha256.Size]byte, n int, s string) bool {
	if len(s) != n {
		return false
	}
	got, _ := stringDigest(s)
	return got == sum
}

func bytesDigestMatches(sum [sha256.Size]byte, n int, b []byte) bool {
	if len(b) != n {
		return false
	}
	got, _ := bytesDigest(b)
	return got == sum
}

// ApplyExternal judges a fetched snapshot. UI thread (Buffer.Reset).
func (m *Manager) ApplyExternal(d *Doc, snap ExternalSnapshot) ReloadResult {
	m.mu.RLock()
	rel, isExt, isImg, isBin, truncated, enc, imageData, savedHash, savedLen := d.Rel, d.External(), d.IsImage, d.IsBinary, d.Truncated, d.encoding, d.ImageData, d.savedHash, d.savedLen
	m.mu.RUnlock()
	if isExt {
		return ReloadNone
	}
	if IsUntitledKey(rel) || truncated {
		return ReloadNone
	}
	info, data := snap.Info, snap.Data
	if isImg {
		if bytes.Equal(data, imageData) {
			m.mu.Lock()
			d.DiskSize = info.Size
			d.DiskMod = info.ModTime
			m.mu.Unlock()
			return ReloadNone
		}
		hash, n := bytesDigest(data)
		m.mu.Lock()
		d.ImageData = data
		d.savedHash = hash
		d.savedLen = n
		d.DiskSize = info.Size
		d.DiskMod = info.ModTime
		d.Conflict = false
		m.mu.Unlock()
		return Reloaded
	}
	if isBin {
		if bytesDigestMatches(savedHash, savedLen, data) {
			m.mu.Lock()
			d.DiskSize = info.Size
			d.DiskMod = info.ModTime
			m.mu.Unlock()
			return ReloadNone
		}
		hash, n := bytesDigest(data)
		m.mu.Lock()
		d.ImageData = nil
		d.savedHash = hash
		d.savedLen = n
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
	hash, n := stringDigest(text)
	d.Buffer.Reset(text)
	d.Buffer.MarkSaved()
	m.mu.Lock()
	d.encoding = meta
	d.savedHash = hash
	d.savedLen = n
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
	return m.CheckSaveConflictContext(context.Background(), d)
}

// CheckSaveConflictContext is CheckSaveConflict with a caller context;
// safe to call off the UI thread (all IO is Transport IO).
func (m *Manager) CheckSaveConflictContext(ctx context.Context, d *Doc) SaveConflict {
	m.mu.RLock()
	rel, diskSize, diskMod, savedHash, savedLen, isExt, isImg, isBin, truncated := d.Rel, d.DiskSize, d.DiskMod, d.savedHash, d.savedLen, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt || isImg || isBin || truncated {
		return SaveOK
	}
	if IsUntitledKey(rel) {
		return SaveOK
	}
	info, err := m.t.Stat(ctx, rel)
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
	data, err := m.t.Read(ctx, rel)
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
	if !ok || !digestMatches(savedHash, savedLen, text) {
		return SaveChanged
	}
	m.mu.Lock()
	d.DiskSize = info.Size
	d.DiskMod = info.ModTime
	m.mu.Unlock()
	return SaveOK
}

// ReloadFetch holds decoded disk content fetched off the UI thread;
// apply it on the UI thread via ApplyReload.
type ReloadFetch struct {
	info transport.Info
	text string
	meta docEncoding
}

// FetchReloadContext reads and decodes d from disk off the UI thread.
func (m *Manager) FetchReloadContext(ctx context.Context, d *Doc) (ReloadFetch, error) {
	m.mu.RLock()
	rel, isExt, isImg, isBin, truncated := d.Rel, d.External(), d.IsImage, d.IsBinary, d.Truncated
	m.mu.RUnlock()
	if isExt {
		return ReloadFetch{}, ErrExternalReadonly
	}
	if IsUntitledKey(rel) {
		return ReloadFetch{}, ErrUntitledSave
	}
	if isImg || isBin {
		return ReloadFetch{}, ErrImageReadOnly
	}
	if truncated {
		return ReloadFetch{}, ErrTruncatedReadOnly
	}
	info, err := m.t.Stat(ctx, rel)
	if err != nil {
		return ReloadFetch{}, err
	}
	if info.Size > MaxOpenSize {
		return ReloadFetch{}, fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, rel, info.Size, MaxOpenSize)
	}
	data, err := m.t.Read(ctx, rel)
	if err != nil {
		return ReloadFetch{}, err
	}
	if int64(len(data)) > MaxOpenSize {
		return ReloadFetch{}, fmt.Errorf("%w: %s is too large to edit (%d > %d bytes)", ErrTooLarge, rel, len(data), MaxOpenSize)
	}
	text, meta, ok := decodeText(data)
	if !ok {
		return ReloadFetch{}, fmt.Errorf("%s looks like a binary file", rel)
	}
	return ReloadFetch{info: info, text: text, meta: meta}, nil
}

// ApplyReload installs a fetched reload into d's buffer and metadata. UI thread.
func (m *Manager) ApplyReload(d *Doc, rf ReloadFetch) {
	m.applyReloaded(d, rf.info, rf.text, rf.meta)
}

// Reload discards edits and loads disk via the shared decode chain. UI thread.
func (m *Manager) Reload(d *Doc) error {
	return m.ReloadContext(context.Background(), d)
}

// ReloadContext fetches and applies a reload; callers off the UI thread
// should use FetchReloadContext + ApplyReload on the UI thread instead.
func (m *Manager) ReloadContext(ctx context.Context, d *Doc) error {
	rf, err := m.FetchReloadContext(ctx, d)
	if err != nil {
		return err
	}
	m.ApplyReload(d, rf)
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
