package buffers

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"

	"vsgo/internal/transport"
)

// mustEncodeText encodes s with enc for fixtures built in-test (no
// binary fixture files, T-0038).
func mustEncodeText(t *testing.T, enc *encoding.Encoder, s string) []byte {
	t.Helper()
	out, err := enc.Bytes([]byte(s))
	if err != nil {
		t.Fatalf("encode %q: %v", s, err)
	}
	return out
}

func gbkBytes(t *testing.T, s string) []byte {
	t.Helper()
	return mustEncodeText(t, simplifiedchinese.GBK.NewEncoder(), s)
}

func utf16Bytes(t *testing.T, order unicode.Endianness, s string) []byte {
	t.Helper()
	return mustEncodeText(t, unicode.UTF16(order, unicode.UseBOM).NewEncoder(), s)
}

// T-0038: decode→encode round-trip per coding. wantReenc defaults to
// the input bytes; EOL-normalization cases state their own.
func TestDecodeEncodeRoundTrip(t *testing.T) {
	utf16le := utf16Bytes(t, unicode.LittleEndian, "你好，世界\n")
	utf16be := utf16Bytes(t, unicode.BigEndian, "你好，世界\n")
	gbk := gbkBytes(t, "你好，世界\n")
	gbkCRLF := gbkBytes(t, "你好\r\n世界\r\n")
	cases := []struct {
		name      string
		data      []byte
		wantText  string
		wantLabel string
		wantEOL   EOLKind
		wantReenc []byte // nil → data
	}{
		{"utf8 no bom", []byte("hello\nworld\n"), "hello\nworld\n", "UTF-8", EOLLF, nil},
		{"utf8 bom", append([]byte{0xEF, 0xBB, 0xBF}, []byte("héllo\n")...), "héllo\n", "UTF-8 BOM", EOLLF, nil},
		{"utf16le bom", utf16le, "你好，世界\n", "UTF-16 LE BOM", EOLLF, nil},
		{"utf16be bom", utf16be, "你好，世界\n", "UTF-16 BE BOM", EOLLF, nil},
		{"gbk", gbk, "你好，世界\n", "GBK", EOLLF, nil},
		{"gbk crlf", gbkCRLF, "你好\n世界\n", "GBK", EOLCRLF, nil},
		// 0x93/0x94 are the Win1252 curly quotes; the spaces make the
		// pairings invalid GBK so the round-trip gate must refuse GBK.
		{"windows1252", []byte{0x93, ' ', 'h', 'i', ' ', 0x94}, "“ hi ”", "Windows-1252", EOLLF, nil},
		{"crlf", []byte("a\r\nb\r\n"), "a\nb\n", "UTF-8", EOLCRLF, nil},
		{"mixed records crlf", []byte("a\nb\r\nc\rd\n"), "a\nb\nc\nd\n", "UTF-8", EOLCRLF, []byte("a\r\nb\r\nc\r\nd\r\n")},
		{"lone cr records lf", []byte("a\rb\r"), "a\nb\n", "UTF-8", EOLLF, []byte("a\nb\n")},
		{"empty", nil, "", "UTF-8", EOLLF, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, meta, ok := decodeText(tc.data)
			if !ok {
				t.Fatalf("decodeText(% x) ok=false", tc.data)
			}
			if text != tc.wantText {
				t.Errorf("text = %q, want %q", text, tc.wantText)
			}
			if meta.label() != tc.wantLabel {
				t.Errorf("label = %q, want %q", meta.label(), tc.wantLabel)
			}
			if meta.eol != tc.wantEOL {
				t.Errorf("eol = %v, want %v", meta.eol, tc.wantEOL)
			}
			wantReenc := tc.wantReenc
			if wantReenc == nil {
				wantReenc = tc.data
			}
			if got := encodeText(text, meta); !bytes.Equal(got, wantReenc) {
				t.Errorf("re-encode = % x, want % x", got, wantReenc)
			}
		})
	}
}

// T-0038: a truncated UTF-16 stream (BOM + odd trailing byte) is the
// one input decodeText refuses — Open surfaces it as binary.
func TestDecodeTruncatedUTF16Refused(t *testing.T) {
	if _, _, ok := decodeText([]byte{0xFF, 0xFE, 'a'}); ok {
		t.Fatal("decodeText(truncated UTF-16) ok=true, want false")
	}
}

// T-0038: runes the target charset cannot represent degrade to '?'
// on save instead of failing it or switching charsets.
func TestEncodeUnrepresentableRuneDegrades(t *testing.T) {
	for _, kind := range []textEncoding{encGBK, encWindows1252} {
		got := encodeText("x😀y", docEncoding{kind: kind})
		if string(got) != "x?y" {
			t.Errorf("kind %v: = %q, want %q", kind, got, "x?y")
		}
	}
	// The zero meta is the new-file default: UTF-8, no BOM, LF.
	if got := encodeText("a\nb", docEncoding{}); string(got) != "a\nb" {
		t.Errorf("default meta encode = %q, want %q", got, "a\nb")
	}
}

// T-0038 Open integration: GBK and UTF-16LE files open (UTF-16 past
// the NUL sniff via its BOM), expose text+meta, and Save reproduces
// the original bytes; a NUL-bearing file without a BOM is still
// refused as binary (pre-T-0038 semantics).
func TestOpenDecodesAndSaveReproduces(t *testing.T) {
	dir := t.TempDir()
	gbk := gbkBytes(t, "你好，世界\n")
	utf16 := utf16Bytes(t, unicode.LittleEndian, "你好，世界\r\n")
	files := map[string][]byte{
		"gbk.txt":   gbk,
		"utf16.txt": utf16,
		"nul.txt":   {'a', 0, 'b'},
	}
	for rel, data := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)

	d, err := m.Open("gbk.txt")
	if err != nil {
		t.Fatalf("Open(gbk.txt): %v", err)
	}
	if got := d.Buffer.String(); got != "你好，世界\n" {
		t.Fatalf("gbk buffer = %q", got)
	}
	if d.EncodingLabel() != "GBK" || d.EOL() != EOLLF {
		t.Fatalf("gbk meta = %q/%v, want GBK/LF", d.EncodingLabel(), d.EOL())
	}
	if err := m.Save(d); err != nil {
		t.Fatalf("Save(gbk): %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "gbk.txt")); !bytes.Equal(got, gbk) {
		t.Fatalf("gbk saved = % x, want % x", got, gbk)
	}

	u, err := m.Open("utf16.txt")
	if err != nil {
		t.Fatalf("Open(utf16.txt): %v", err)
	}
	if got := u.Buffer.String(); got != "你好，世界\n" {
		t.Fatalf("utf16 buffer = %q", got)
	}
	if u.EncodingLabel() != "UTF-16 LE BOM" || u.EOL() != EOLCRLF {
		t.Fatalf("utf16 meta = %q/%v, want UTF-16 LE BOM/CRLF", u.EncodingLabel(), u.EOL())
	}
	if err := m.Save(u); err != nil {
		t.Fatalf("Save(utf16): %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "utf16.txt")); !bytes.Equal(got, utf16) {
		t.Fatalf("utf16 saved = % x, want % x", got, utf16)
	}

	if _, err := m.Open("nul.txt"); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("Open(nul.txt) err = %v, want binary refusal", err)
	}
}

// T-0038: an external change that only re-codes the same text adopts
// the new coding on a clean reload; a dirty buffer conflicts and
// keeps its own text and coding untouched.
func TestApplyExternalAdoptsNewCoding(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}

	gbk := gbkBytes(t, "你好，世界\n")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), gbk, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := lt.Stat(context.Background(), "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.ApplyExternal(d, ExternalSnapshot{Info: info, Data: gbk}); got != Reloaded {
		t.Fatalf("ApplyExternal(clean GBK) = %v, want Reloaded", got)
	}
	if got := d.Buffer.String(); got != "你好，世界\n" {
		t.Fatalf("reloaded buffer = %q", got)
	}
	if d.EncodingLabel() != "GBK" {
		t.Fatalf("reloaded label = %q, want GBK", d.EncodingLabel())
	}

	// Same bytes again: on-disk comparison is coding-aware, so this
	// is "unchanged", not another reload.
	if got := m.ApplyExternal(d, ExternalSnapshot{Info: info, Data: gbk}); got != ReloadNone {
		t.Fatalf("ApplyExternal(same GBK) = %v, want ReloadNone", got)
	}

	// Dirty buffer + external change: conflict, meta untouched.
	d.Buffer.Set("mine\n")
	other := gbkBytes(t, "别人\n")
	otherInfo := info
	otherInfo.Size = int64(len(other))
	if got := m.ApplyExternal(d, ExternalSnapshot{Info: otherInfo, Data: other}); got != ReloadConflict {
		t.Fatalf("ApplyExternal(dirty) = %v, want ReloadConflict", got)
	}
	if got := d.Buffer.String(); got != "mine\n" {
		t.Fatalf("conflict buffer = %q, want untouched", got)
	}
	if d.EncodingLabel() != "GBK" {
		t.Fatalf("conflict label = %q, want GBK (unchanged)", d.EncodingLabel())
	}
}

// T-0038 regression: a CRLF file whose buffer is untouched must not
// read as externally changed — the snapshot is LF internally, so the
// equality check has to run on re-encoded on-disk bytes.
func TestApplyExternalUnchangedCRLFIsNone(t *testing.T) {
	dir := t.TempDir()
	data := []byte("a\r\nb\r\n")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(lt)
	d, err := m.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	info, err := lt.Stat(context.Background(), "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.ApplyExternal(d, ExternalSnapshot{Info: info, Data: data}); got != ReloadNone {
		t.Fatalf("ApplyExternal(unchanged CRLF) = %v, want ReloadNone", got)
	}
	if d.EOL() != EOLCRLF {
		t.Fatalf("EOL = %v, want CRLF", d.EOL())
	}
}

func TestSetEOLFlipsSaveEncoding(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewManager(lt).Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	d.SetEOL(EOLLF) // unchanged: no-op
	if d.EOL() != EOLLF {
		t.Fatalf("EOL = %v, want LF", d.EOL())
	}
	d.SetEOL(EOLCRLF)
	if got := d.EncodingStatusLabel(); got != "UTF-8 · CRLF" {
		t.Fatalf("label = %q, want UTF-8 · CRLF", got)
	}
	if !bytes.Equal(encodeText(d.Buffer.String(), d.encoding), []byte("a\r\nb\r\n")) {
		t.Fatal("encode after SetEOL(CRLF) is not CRLF")
	}
}
