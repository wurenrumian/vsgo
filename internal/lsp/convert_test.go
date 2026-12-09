package lsp

import "testing"

// "aé中😀b": bytes a=1 é=2 中=3 😀=4 b=1 (total 11);
// UTF-16 units: a=1 é=1 中=1 😀=2 b=1 (total 6).
const sample = "aé中😀b"

func TestByteColToUTF16(t *testing.T) {
	cases := []struct{ byteCol, want int }{
		{0, 0}, {1, 1}, {3, 2}, {6, 3}, {10, 5}, {11, 6},
		{-5, 0}, {999, 6},
		// Inside a multi-byte rune snaps to the rune start.
		{2, 1}, {8, 3},
	}
	for _, c := range cases {
		if got := ByteColToUTF16(sample, c.byteCol); got != c.want {
			t.Errorf("ByteColToUTF16(%d) = %d, want %d", c.byteCol, got, c.want)
		}
	}
}

func TestUTF16ColToByteCol(t *testing.T) {
	cases := []struct{ u16, want int }{
		{0, 0}, {1, 1}, {2, 3}, {3, 6}, {5, 10}, {6, 11},
		{-1, 0}, {999, 11},
		// Inside the surrogate pair snaps to the rune start.
		{4, 6},
	}
	for _, c := range cases {
		if got := UTF16ColToByteCol(sample, c.u16); got != c.want {
			t.Errorf("UTF16ColToByteCol(%d) = %d, want %d", c.u16, got, c.want)
		}
	}
}

func TestRoundTripAtBoundaries(t *testing.T) {
	for _, byteCol := range []int{0, 1, 3, 6, 10, 11} {
		u := ByteColToUTF16(sample, byteCol)
		if got := UTF16ColToByteCol(sample, u); got != byteCol {
			t.Errorf("round trip byteCol %d -> u16 %d -> byteCol %d", byteCol, u, got)
		}
	}
}

func TestTrimLineEnding(t *testing.T) {
	for in, want := range map[string]string{
		"abc\n": "abc", "abc\r\n": "abc", "abc\r": "abc", "abc": "abc",
	} {
		if got := TrimLineEnding(in); got != want {
			t.Errorf("TrimLineEnding(%q) = %q, want %q", in, got, want)
		}
	}
}
