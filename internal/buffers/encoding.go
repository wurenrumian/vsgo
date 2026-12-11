package buffers

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

// On-disk text coding (T-0038). The editor buffer always holds UTF-8
// text with LF endings internally; docEncoding remembers how the file
// was coded on disk so Save can reproduce it faithfully (保码回写)
// instead of silently rewriting a GBK/UTF-16/CRLF file as UTF-8/LF.
//
// Decode chain (decodeText), in order:
//  1. BOM: UTF-8 BOM is stripped and remembered; UTF-16LE/BE BOMs are
//     decoded with x/text unicode.UTF16(…, UseBOM) and remembered
//     with bom=true. A UTF-16 BOM is also the license to bypass the
//     NUL sniff in Open — ASCII in UTF-16 is mostly NULs.
//  2. Strict UTF-8 (utf8.Valid).
//  3. GBK, only when it round-trips: decode, re-encode, and require
//     the result to equal the original bytes exactly. x/text's GBK
//     decoder silently replaces invalid sequences with U+FFFD, so a
//     decode-error check alone would claim GBK for almost anything;
//     the round-trip equality is the actual test.
//  4. Windows-1252, which maps every byte and never fails.
//
// EOL: decoded text containing "\r\n" is CRLF; everything is
// normalized to LF internally ("\r\n"→"\n", then lone "\r"→"\n").
// A lone-\r (classic Mac) file therefore records LF and saves back
// with LF — accepted, documented loss (T-0038 report).

type textEncoding int

const (
	encUTF8 textEncoding = iota
	encUTF16LE
	encUTF16BE
	encGBK
	encWindows1252
)

// EOLKind is a Doc's remembered on-disk line ending, exported for the
// status bar. The zero value is LF, matching a new/untitled doc.
type EOLKind int

const (
	EOLLF EOLKind = iota
	EOLCRLF
)

func (e EOLKind) String() string {
	if e == EOLCRLF {
		return "CRLF"
	}
	return "LF"
}

// docEncoding is the remembered on-disk coding of a Doc. The zero
// value is the default for new files: UTF-8, no BOM, LF.
type docEncoding struct {
	kind textEncoding
	bom  bool
	eol  EOLKind
}

// label is the status-bar encoding name without EOL, BOM included
// when present: "UTF-8", "UTF-8 BOM", "UTF-16 LE BOM", "GBK",
// "Windows-1252", …
func (m docEncoding) label() string {
	switch m.kind {
	case encUTF16LE:
		return withBOM("UTF-16 LE", m.bom)
	case encUTF16BE:
		return withBOM("UTF-16 BE", m.bom)
	case encGBK:
		return "GBK"
	case encWindows1252:
		return "Windows-1252"
	default:
		return withBOM("UTF-8", m.bom)
	}
}

func withBOM(s string, bom bool) string {
	if bom {
		return s + " BOM"
	}
	return s
}

// statusLabel is the full status-bar item: "GBK · LF",
// "UTF-16 LE BOM · CRLF", … (the "·" separator matches the branch
// item's changed-count suffix).
func (m docEncoding) statusLabel() string {
	return m.label() + " · " + m.eol.String()
}

// EncodingStatusLabel is the active doc's status-bar text for the
// encoding item. A doc with no remembered coding (created outside
// Open) reports the UTF-8/LF default.
func (d *Doc) EncodingStatusLabel() string {
	return d.encoding.statusLabel()
}

// EncodingLabel is the remembered on-disk encoding name: "UTF-8",
// "UTF-8 BOM", "UTF-16 LE BOM", "GBK", "Windows-1252", …
func (d *Doc) EncodingLabel() string { return d.encoding.label() }

// EOL is the remembered on-disk line ending (LF by default).
func (d *Doc) EOL() EOLKind { return d.encoding.eol }

// TextMeta is the exported opaque form of a Doc's remembered on-disk
// coding (charset, BOM, EOL), returned by DecodeText and consumed by
// EncodeText. Callers outside the package (e.g. replace-all on closed
// files) must treat it as opaque: only round-trip it.
type TextMeta = docEncoding

// DecodeText converts on-disk bytes to internal UTF-8/LF text plus the
// meta needed to re-encode them faithfully (GBK, Windows-1252,
// UTF-16 LE/BE, UTF-8 BOM, CRLF). ok is false for undecodable input
// (truncated BOM-claimed UTF-16), which yields "" and the zero meta:
// callers must skip such files rather than replace on empty text (an
// empty-matching regex would otherwise overwrite them).
func DecodeText(data []byte) (string, TextMeta, bool) {
	text, meta, ok := decodeText(data)
	if !ok {
		return "", TextMeta{}, false
	}
	return text, meta, true
}

// EncodeText converts internal UTF-8/LF text back to on-disk bytes in
// meta's coding (see DecodeText).
func EncodeText(text string, meta TextMeta) []byte {
	return encodeText(text, meta)
}

var (
	utf8BOM    = []byte{0xEF, 0xBB, 0xBF}
	utf16LEBOM = []byte{0xFF, 0xFE}
	utf16BEBOM = []byte{0xFE, 0xFF}
)

// hasUTF16BOM reports whether data starts with a UTF-16 BOM — the
// only coding whose NULs must not trip the binary sniff in Open.
func hasUTF16BOM(data []byte) bool {
	return bytes.HasPrefix(data, utf16LEBOM) || bytes.HasPrefix(data, utf16BEBOM)
}

// decodeText converts on-disk bytes to the internal representation:
// UTF-8 text with LF endings, plus the meta needed to save back.
// ok is false only for a BOM-claimed UTF-16 stream that cannot be
// decoded (odd byte count or a decoder error); every other input
// decodes, worst case as Windows-1252.
func decodeText(data []byte) (text string, meta docEncoding, ok bool) {
	switch {
	case bytes.HasPrefix(data, utf8BOM):
		rest := data[len(utf8BOM):]
		meta = docEncoding{kind: encUTF8, bom: true}
		if !utf8.Valid(rest) {
			// BOM says UTF-8 but the payload is not: keep the
			// remainder readable instead of refusing the file.
			rest = []byte(strings.ToValidUTF8(string(rest), "�"))
		}
		text = string(rest)
	case hasUTF16BOM(data):
		if len(data)%2 != 0 {
			return "", docEncoding{}, false
		}
		var order unicode.Endianness
		meta.kind = encUTF16LE
		if bytes.HasPrefix(data, utf16BEBOM) {
			order = unicode.BigEndian
			meta.kind = encUTF16BE
		} else {
			order = unicode.LittleEndian
		}
		meta.bom = true
		out, err := unicode.UTF16(order, unicode.UseBOM).NewDecoder().Bytes(data)
		if err != nil {
			return "", docEncoding{}, false
		}
		text = string(out)
	case utf8.Valid(data):
		meta = docEncoding{kind: encUTF8}
		text = string(data)
	default:
		if dec, err := simplifiedchinese.GBK.NewDecoder().Bytes(data); err == nil {
			// Round-trip gate: only a byte-exact re-encode earns
			// the GBK label (and the obligation to write GBK back).
			if re, err := simplifiedchinese.GBK.NewEncoder().Bytes(dec); err == nil && bytes.Equal(re, data) {
				meta = docEncoding{kind: encGBK}
				text = string(dec)
				break
			}
		}
		out, _ := charmap.Windows1252.NewDecoder().Bytes(data)
		meta = docEncoding{kind: encWindows1252}
		text = string(out)
	}
	meta.eol = detectEOL(text)
	return normalizeEOL(text), meta, true
}

func detectEOL(text string) EOLKind {
	if strings.Contains(text, "\r\n") {
		return EOLCRLF
	}
	return EOLLF
}

// normalizeEOL folds CRLF and lone CR to LF for the internal text.
func normalizeEOL(text string) string {
	if !strings.ContainsRune(text, '\r') {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// encodeText converts internal LF text back to on-disk bytes in
// meta's coding: EOL first (LF→CRLF when remembered), then the
// charset, with the BOM prepended when remembered. Runes the target
// charset cannot represent degrade to '?' rather than failing the
// save (pasting an emoji into a GBK file) — visible on reopen, never
// a silent charset switch.
func encodeText(text string, meta docEncoding) []byte {
	text = normalizeEOL(text)
	if meta.eol == EOLCRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	switch meta.kind {
	case encUTF16LE, encUTF16BE:
		order := unicode.LittleEndian
		bom := utf16LEBOM
		if meta.kind == encUTF16BE {
			order = unicode.BigEndian
			bom = utf16BEBOM
		}
		body := encodeRunes(unicode.UTF16(order, unicode.IgnoreBOM).NewEncoder(), text)
		if meta.bom {
			return append(append([]byte{}, bom...), body...)
		}
		return body
	case encGBK:
		return encodeRunes(simplifiedchinese.GBK.NewEncoder(), text)
	case encWindows1252:
		return encodeRunes(charmap.Windows1252.NewEncoder(), text)
	default: // encUTF8
		body := []byte(text)
		if meta.bom {
			return append(append([]byte{}, utf8BOM...), body...)
		}
		return body
	}
}

// encodeRunes encodes text whole; on an unsupported rune (the x/text
// encoders return an error and no output at all) it retries rune by
// rune, substituting '?' for each rune the charset lacks. '?' is
// ASCII, representable in every target coding here.
func encodeRunes(enc *encoding.Encoder, text string) []byte {
	if out, err := enc.Bytes([]byte(text)); err == nil {
		return out
	}
	var buf bytes.Buffer
	for _, r := range text {
		out, err := enc.Bytes([]byte(string(r)))
		if err != nil {
			buf.WriteByte('?')
			continue
		}
		buf.Write(out)
	}
	return buf.Bytes()
}
