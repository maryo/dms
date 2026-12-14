package mkvpatch

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// track is a TrackEntry of the given number, type, codec and encodings.
func track(n, typ byte, codec string, encodings ...[]byte) []byte {
	c := [][]byte{uintEl(idTrackNumber, n), uintEl(idTrackType, typ), el(idCodecID, []byte(codec))}
	if len(encodings) > 0 {
		c = append(c, el(idEncodings, encodings...))
	}
	return el(idTrackEntry, c...)
}

func compression(algo byte, settings string) []byte {
	c := [][]byte{uintEl(idCompAlgo, algo)}
	if settings != "" {
		c = append(c, el(idCompSettings, []byte(settings)))
	}
	return el(idEncoding, el(idCompression, c...))
}

// block is a BlockGroup with a Block of the track with the frame, and its
// duration; a SimpleBlock for track 1 (the video).
func block(n byte, frame string) []byte {
	if n == 1 {
		return el(0xA3, append([]byte{0x80 | n, 0, 0, 0x80}, frame...))
	}
	return el(idBlockGroup, el(idBlock, append([]byte{0x80 | n, 0, 0, 0}, frame...)), uintEl(0x9B, 10))
}

func matroska(tracks [][]byte, blocks ...[]byte) []byte {
	seg := bytes.Join([][]byte{
		el(0x1549A966, el(0x4D80, []byte("test"))),
		el(idTracks, tracks...),
		el(idCluster, append([][]byte{el(0xE7, []byte{0})}, blocks...)...),
	}, nil)
	head := el(idEBML, el(0x4282, []byte("matroska")))
	return bytes.Join([][]byte{head, el(idSegment, seg)}, nil)
}

func plainRead(t *testing.T, f []byte) []byte {
	t.Helper()
	return readOpts(t, f, Options{PlainText: true})
}

func readOpts(t *testing.T, f []byte, o Options) []byte {
	t.Helper()
	r, ok, err := Open(bytes.NewReader(f), o)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(f) {
		t.Fatalf("length %d, want %d", len(got), len(f))
	}
	return got
}

// voided is the BlockGroup with the block shortened to the frame, then a
// Void of k bytes.
func voided(n byte, frame string, k int) []byte {
	v, _ := voidElement(int64(k))
	return el(idBlockGroup, el(idBlock, append([]byte{0x80 | n, 0, 0, 0}, frame...)), v, uintEl(0x9B, 10))
}

var plainTracks = [][]byte{
	track(1, 1, "V_MPEG4/ISO/AVC"),
	track(2, 0x11, "S_TEXT/UTF8"),
	track(3, 0x11, "S_TEXT/ASS"),
	track(4, 0x11, "S_TEXT/UTF8", compression(0, "")),
	track(5, 0x11, "S_TEXT/UTF8", compression(3, "- ")),
}

func testPlain(t *testing.T, cases []struct{ block, want []byte }) {
	t.Helper()
	for _, c := range cases {
		f := matroska(plainTracks, block(1, "video"), c.block, block(1, "more video"))
		got := plainRead(t, f)
		want := matroska(plainTracks, block(1, "video"), c.want, block(1, "more video"))
		if !bytes.Equal(got, want) {
			t.Errorf("%q: got\n%q\nwant\n%q", c.block, got, want)
		}
	}
}

func TestPlainText(t *testing.T) {
	testPlain(t, []struct{ block, want []byte }{
		{block(2, "{\\an8}Ahoj\r\n- Čau"), voided(2, "Ahoj\r\n- Čau", 6)},
		{block(2, "<i>Ahoj</i> <font color=\"#ff0\">ty</font>"), voided(2, "Ahoj ty", 33)},
		{block(2, "a < b <Ahoj>"), block(2, "a < b <Ahoj>")},
		{block(3, "1,0,Default,,0,0,0,,{\\i1}Hi{\\i0}\\Nthere\\hnow"), voided(3, "1,0,Default,,0,0,0,,Hi\\Nthere\\hnow", 10)},
		{block(3, "1,0,Default,,0,0,0,,{\\an8}Hi\x00"), voided(3, "1,0,Default,,0,0,0,,Hi\x00", 6)},
		{block(5, "{\\an8}Ahoj"), voided(5, "Ahoj", 6)},
		// not text subtitles, not text, not in a group
		{block(2, "{\\an8}\x00x"), block(2, "{\\an8}\x00x")},
		{el(idBlockGroup, el(idBlock, []byte("\x82\x00\x00\x00{\\an8}x")), []byte{0x9B}), el(idBlockGroup, el(idBlock, []byte("\x82\x00\x00\x00{\\an8}x")), []byte{0x9B})},
		{block(1, "{\\an8}x"), block(1, "{\\an8}x")},
		{block(1, "<i>x</i>"), block(1, "<i>x</i>")},
		{block(4, "{\\an8}x"), block(4, "{\\an8}x")},
	})
}

func TestPlainTextPadded(t *testing.T) {
	defer func() { voids = true }()
	voids = false
	testPlain(t, []struct{ block, want []byte }{
		// centred: half the room before, half after
		{block(2, "{\\an8}Ahoj\r\n- Čau"), block(2, "   Ahoj   \r\n- Čau")},
		{block(2, "- Ne.\n{\\i1}- Jo.{\\i0}"), block(2, "- Ne.\n     - Jo.     ")},
		{block(2, "<i>Ahoj</i> <font color=\"#ff0\">ty</font>"), block(2, strings.Repeat(" ", 16)+"Ahoj ty"+strings.Repeat(" ", 17))},
		{block(3, "1,0,Default,,0,0,0,,{\\i1}Hi{\\i0}\\Nthere"), block(3, "1,0,Default,,0,0,0,,     Hi     \\Nthere")},
		// the stripped start stays: padded after
		{block(5, "{\\an8}Ahoj"), block(5, "Ahoj      ")},
	})
}

func TestPlainTextAnywhere(t *testing.T) {
	defer func(c int64) { chunk = c }(chunk)
	chunk = 7
	tracks := [][]byte{track(1, 1, "V_MPEG4/ISO/AVC"), track(2, 0x11, "S_TEXT/UTF8")}
	f := matroska(tracks, block(1, strings.Repeat("v", 50)), block(2, "{\\an8}Nahoře\r\nDruhý řádek"), block(1, "{\\an8}"))
	want := matroska(tracks, block(1, strings.Repeat("v", 50)), voided(2, "Nahoře\r\nDruhý řádek", 6), block(1, "{\\an8}"))
	if got := plainRead(t, f); !bytes.Equal(got, want) {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
	// from anywhere, as a seek would read it
	r, _, _ := Open(bytes.NewReader(f), Options{PlainText: true})
	for at := range len(f) {
		r.Seek(int64(at), io.SeekStart)
		got, _ := io.ReadAll(r)
		if !bytes.Equal(got, want[at:]) {
			t.Fatalf("from %d: got %q", at, got)
		}
	}
}

func TestPlainTextWithTrackLimit(t *testing.T) {
	tracks := [][]byte{track(1, 1, "V_MPEG4/ISO/AVC"), track(2, 0x11, "S_TEXT/UTF8"), track(3, 0x11, "S_TEXT/UTF8")}
	f := matroska(tracks, block(2, "{\\an8}Ahoj"))
	r, ok, err := Open(bytes.NewReader(f), Options{Rules: Rules{MaxTracks: 2}, PlainText: true})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, _ := io.ReadAll(r)
	if !bytes.HasSuffix(got, voided(2, "Ahoj", 6)) {
		t.Errorf("got %q", got)
	}
	tr, err := ReadTracks(bytes.NewReader(got))
	if err != nil || len(tr.Entries) != 2 {
		t.Errorf("tracks %v, %v", tr, err)
	}
}

func TestLineBreak(t *testing.T) {
	for _, c := range []struct {
		o           Options
		block, want []byte
	}{
		// LF for CR: the same length
		{Options{LineBreak: []byte("\r")}, block(2, "- Ahoj.\n- Čau."), block(2, "- Ahoj.\r- Čau.")},
		// a byte shorter: a space, no room for a Void
		{Options{LineBreak: []byte("\r")}, block(2, "- Ahoj.\r\n- Čau."), block(2, "- Ahoj. \r- Čau.")},
		{Options{LineBreak: []byte("\r")}, block(2, "a\r\nb\r\nc"), voided(2, "a\rb\rc", 2)},
		{Options{LineBreak: []byte("\r"), PlainText: true}, block(2, "{\\an8}- Ahoj.\r\n<i>- Čau.</i>"), voided(2, "- Ahoj.\r- Čau.", 14)},
		// no room for a longer one
		{Options{LineBreak: []byte("\r\n")}, block(2, "a\nb"), block(2, "a\nb")},
		// ASS's \N too
		{Options{LineBreak: []byte("\r")}, block(3, "1,0,Default,,0,0,0,,- Ahoj.\\N- Čau."), block(3, "1,0,Default,,0,0,0,,- Ahoj. \r- Čau.")},
		{Options{LineBreak: []byte("\r"), PlainText: true}, block(3, "1,0,Default,,0,0,0,,{\\an8}a\\Nb\\hc"), voided(3, "1,0,Default,,0,0,0,,a\rb\\hc", 7)},
	} {
		f := matroska(plainTracks, block(1, "video"), c.block)
		got := readOpts(t, f, c.o)
		if want := matroska(plainTracks, block(1, "video"), c.want); !bytes.Equal(got, want) {
			t.Errorf("%q: got\n%q\nwant\n%q", c.block, got, want)
		}
	}
}

func TestHiddenTracks(t *testing.T) {
	tracks := [][]byte{track(1, 1, "V_MPEG4/ISO/AVC"), track(2, 0x11, "S_TEXT/UTF8"), track(3, 0x11, "S_TEXT/UTF8")}
	left := block(3, "Left out")
	f := matroska(tracks, block(1, "video"), left, block(2, "Kept"), block(3, "{\\an8}x"))
	got := readOpts(t, f, Options{Rules: Rules{MaxTracks: 2}})
	hidden := append([]byte{idVoid}, left[1:]...)
	if !bytes.Contains(got, append(append(append([]byte(nil), hidden...), block(2, "Kept")...), idVoid)) {
		t.Errorf("got %q", got)
	}
}
