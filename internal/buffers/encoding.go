package buffers

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// On-disk coding: buffer holds UTF-8/LF; Save reproduces the recorded
// coding (BOM/charset/EOL). Decode chain: BOM (UTF-8 stripped, UTF-16
// decoded) -> strict UTF-8 -> GBK only on byte-exact round-trip ->
// Windows-1252 (never fails). Lone-CR files record LF and save as LF.

type textEncoding int

const (
	encUTF8 textEncoding = iota
	encUTF16LE
	encUTF16BE
	encGBK
	encWindows1252
)

// EOLKind is a remembered on-disk line ending; zero value is LF.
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

type docEncoding struct {
	kind textEncoding
	bom  bool
	eol  EOLKind
}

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

func (m docEncoding) statusLabel() string {
	return m.label() + " · " + m.eol.String()
}

func (d *Doc) EncodingStatusLabel() string {
	return d.encoding.statusLabel()
}

func (d *Doc) EncodingLabel() string { return d.encoding.label() }

func (d *Doc) EOL() EOLKind { return d.encoding.eol }

// SetEOL changes the recorded on-disk line ending (UI thread only,
// like applyReloaded); the next Save writes it. No-op if unchanged.
func (d *Doc) SetEOL(kind EOLKind) {
	if d.encoding.eol != kind {
		d.encoding.eol = kind
	}
}

// TextMeta is the opaque remembered coding (charset/BOM/EOL): only
// round-trip it between DecodeText and EncodeText.
type TextMeta = docEncoding

// DecodeText: bytes -> UTF-8/LF plus meta. ok=false (truncated UTF-16)
// yields "" — callers must skip, never replace on empty text.
func DecodeText(data []byte) (string, TextMeta, bool) {
	text, meta, ok := decodeText(data)
	if !ok {
		return "", TextMeta{}, false
	}
	return text, meta, true
}

func EncodeText(text string, meta TextMeta) []byte {
	return encodeText(text, meta)
}

var (
	utf8BOM    = []byte{0xEF, 0xBB, 0xBF}
	utf16LEBOM = []byte{0xFF, 0xFE}
	utf16BEBOM = []byte{0xFE, 0xFF}
)

// hasUTF16BOM: the only coding whose NULs must not trip the binary sniff.
func hasUTF16BOM(data []byte) bool {
	return bytes.HasPrefix(data, utf16LEBOM) || bytes.HasPrefix(data, utf16BEBOM)
}

// decodeText: ok=false only for undecodable BOM-claimed UTF-16.
func decodeText(data []byte) (text string, meta docEncoding, ok bool) {
	switch {
	case bytes.HasPrefix(data, utf8BOM):
		rest := data[len(utf8BOM):]
		meta = docEncoding{kind: encUTF8, bom: true}
		if !utf8.Valid(rest) {
			// Invalid UTF-8 under a UTF-8 BOM: sanitize, keep readable.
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
			// GBK only on byte-exact round-trip (decoder alone over-claims).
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

func normalizeEOL(text string) string {
	if !strings.ContainsRune(text, '\r') {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// encodeText: EOL then charset, BOM prepended. Unrepresentable runes
// degrade to '?' rather than failing or switching charset silently.
func encodeText(text string, meta docEncoding) []byte {
	text = normalizeEOL(text)
	if meta.eol == EOLCRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	switch meta.kind {
	case encUTF16LE, encUTF16BE:
		order := unicode.LittleEndian
		bom := utf16LEBOM
		repl := []byte{'?', 0}
		if meta.kind == encUTF16BE {
			order = unicode.BigEndian
			bom = utf16BEBOM
			repl = []byte{0, '?'}
		}
		body := encodeRunes(unicode.UTF16(order, unicode.IgnoreBOM).NewEncoder(), text, repl)
		if meta.bom {
			return append(append([]byte{}, bom...), body...)
		}
		return body
	case encGBK:
		return encodeRunes(simplifiedchinese.GBK.NewEncoder(), text, []byte{'?'})
	case encWindows1252:
		return encodeRunes(charmap.Windows1252.NewEncoder(), text, []byte{'?'})
	default: // encUTF8
		body := []byte(text)
		if meta.bom {
			return append(append([]byte{}, utf8BOM...), body...)
		}
		return body
	}
}

// encodeRunes encodes text streaming via Transform, substituting repl on
// any unrepresentable rune without per-rune heap allocations.
func encodeRunes(enc *encoding.Encoder, text string, repl []byte) []byte {
	src := []byte(text)
	if out, err := enc.Bytes(src); err == nil {
		return out
	}
	var buf bytes.Buffer
	buf.Grow(len(src))
	var dst [4096]byte
	enc.Reset()
	for len(src) > 0 {
		nDst, nSrc, err := enc.Transform(dst[:], src, true)
		if nDst > 0 {
			buf.Write(dst[:nDst])
		}
		src = src[nSrc:]
		if err == nil {
			break
		}
		if err == transform.ErrShortDst {
			continue
		}
		// Skip one unrepresentable rune and emit the target encoding's '?'.
		_, size := utf8.DecodeRune(src)
		if size <= 0 {
			size = 1
		}
		src = src[size:]
		buf.Write(repl)
		enc.Reset()
	}
	return buf.Bytes()
}
