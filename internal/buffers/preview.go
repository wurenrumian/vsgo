package buffers

import (
	"bytes"
	"context"
	"fmt"
	"unicode/utf8"

	"vsgo/internal/transport"
)

// OpenPreview opens rel read-only when it exceeds MaxOpenSize: only the
// first MaxPreviewSize bytes load; smaller files delegate to Open.
func (m *Manager) OpenPreview(rel string) (*Doc, error) {
	if IsExternalKey(rel) {
		return m.Open(rel)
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
	info, err := m.t.Stat(context.Background(), rel)
	if err != nil {
		return nil, err
	}
	if info.IsDir {
		return nil, fmt.Errorf("%s is a directory", rel)
	}
	if info.Size <= MaxOpenSize {
		return m.Open(rel)
	}
	data, err := m.t.ReadPrefix(rel, MaxPreviewSize)
	if err != nil {
		return nil, err
	}
	if !IsImagePath(rel) && !IsBinaryPath(rel) {
		data, err = preparePreviewData(rel, data)
		if err != nil {
			return nil, err
		}
	}
	d, err = m.openFromBytes(rel, "", data, info.Size, info.ModTime)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	d.Truncated = true
	if d.State != nil {
		d.State.ReadOnly = true
	}
	m.mu.Unlock()
	return d, nil
}

// preparePreviewData trims a multi-byte sequence cut at the cap; BOM'd
// UTF-8/UTF-16 that still cannot decode is an error, never mojibake.
func preparePreviewData(rel string, data []byte) ([]byte, error) {
	if hasUTF16BOM(data) {
		for trim := 0; trim <= 3; trim++ {
			cand := data[:max(0, len(data)-trim)]
			if len(cand) > len(utf16LEBOM) && len(cand)%2 == 0 && !endsHighSurrogate(cand) {
				if _, _, ok := DecodeText(cand); ok {
					return cand, nil
				}
			}
		}
		return nil, fmt.Errorf("%s: cannot decode truncated preview (UTF-16)", rel)
	}
	if bytes.HasPrefix(data, utf8BOM) {
		for trim := 0; trim <= 3; trim++ {
			cand := data[:max(0, len(data)-trim)]
			if len(cand) >= len(utf8BOM) && utf8.Valid(cand[len(utf8BOM):]) {
				return cand, nil
			}
		}
		return nil, fmt.Errorf("%s: cannot decode truncated preview (UTF-8 BOM)", rel)
	}
	truncatedTail := isTruncatedUTF8Tail(data)
	for trim := 0; trim <= 3; trim++ {
		cand := data[:max(0, len(data)-trim)]
		if utf8.Valid(cand) {
			return cand, nil
		}
		if trim == 0 && truncatedTail {
			continue // force the trim before any GBK/Win1252 fallback
		}
		if trim <= 1 {
			if _, meta, ok := DecodeText(cand); ok && meta.kind == encGBK {
				return cand, nil
			}
		}
	}
	if truncatedTail {
		return nil, fmt.Errorf("%s: cannot decode truncated preview (UTF-8)", rel)
	}
	return data, nil // Win1252 fallback in decodeText (never fails)
}

// endsHighSurrogate reports a trailing UTF-16 high surrogate (pair cut).
func endsHighSurrogate(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	lo, hi := data[len(data)-2], data[len(data)-1]
	var u uint16
	if bytes.HasPrefix(data, utf16BEBOM) {
		u = uint16(lo)<<8 | uint16(hi)
	} else {
		u = uint16(hi)<<8 | uint16(lo)
	}
	return u >= 0xD800 && u <= 0xDBFF
}

// isTruncatedUTF8Tail reports whether the final bytes are an incomplete
// UTF-8 sequence (lead byte plus valid continuations, short of its length).
func isTruncatedUTF8Tail(data []byte) bool {
	n := len(data)
	if n == 0 || utf8.Valid(data) {
		return false
	}
	for tailLen := 1; tailLen <= 3 && tailLen <= n; tailLen++ {
		start := n - tailLen
		rem := data[start:]
		lead := rem[0]
		var need int
		switch {
		case lead >= 0xF0:
			need = 4
		case lead >= 0xE0:
			need = 3
		case lead >= 0xC0:
			need = 2
		default:
			continue
		}
		if tailLen >= need {
			continue
		}
		okCont := true
		for _, b := range rem[1:] {
			if b&0xC0 != 0x80 {
				okCont = false
				break
			}
		}
		if okCont && utf8.Valid(data[:start]) {
			return true
		}
	}
	return false
}
