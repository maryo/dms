package mkvpatch

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
)

func el(id uint32, content ...[]byte) []byte {
	c := bytes.Join(content, nil)
	return append(append(encodeID(id), encodeSize(int64(len(c)))...), c...)
}

func uintEl(id uint32, v byte) []byte { return el(id, []byte{v}) }

// entry is a TrackEntry; spec as in tracks().
func entry(n byte, spec string) []byte {
	parts := strings.Split(spec, ":")
	typ := map[string]byte{"v": 1, "a": 2, "s": 0x11}[parts[0]]
	c := [][]byte{uintEl(0xD7, n), uintEl(idTrackType, typ), el(0x86, []byte("S_TEXT/UTF8"))}
	if len(parts) > 1 && parts[1] != "" {
		c = append(c, el(idLanguage, []byte(parts[1])))
	}
	if len(parts) > 2 && parts[2] == "forced" {
		c = append(c, uintEl(idFlagForced, 1))
	}
	if len(parts) > 2 && parts[2] == "sdh" {
		c = append(c, uintEl(idFlagHearing, 1))
	}
	return el(idTrackEntry, c...)
}

// file is a small Matroska file: header, segment (unknown size) with Info,
// Tracks (with a CRC-32 first, as some muxers write) and a cluster.
func file(specs ...string) []byte {
	var entries [][]byte
	entries = append(entries, el(idCRC32, []byte{1, 2, 3, 4}))
	for i, s := range specs {
		entries = append(entries, entry(byte(i+1), s))
	}
	seg := bytes.Join([][]byte{
		el(0x1549A966, el(0x4D80, []byte("test"))), // Info
		el(idTracks, entries...),
		el(idCluster, el(0xE7, []byte{0}), el(0xA3, []byte("block data"))),
	}, nil)
	head := el(idEBML, el(0x4282, []byte("matroska")))
	segHead := append(encodeID(idSegment), 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	return bytes.Join([][]byte{head, segHead, seg}, nil)
}

func TestReadTracks(t *testing.T) {
	f := file("v", "a:cze", "s:eng:sdh", "s:", "s:ger:forced")
	tr, err := ReadTracks(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	var got []Track
	for _, e := range tr.Entries {
		got = append(got, e.Track)
	}
	want := []Track{
		// no Language element: English; no FlagDefault: default
		{Type: "video", Language: "eng", Default: true},
		{Type: "audio", Language: "cze", Default: true},
		{Type: "subtitle", Language: "eng", SDH: true, Default: true},
		{Type: "subtitle", Language: "eng", Default: true},
		{Type: "subtitle", Language: "ger", Forced: true, Default: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestPatched(t *testing.T) {
	f := file("v", "a", "s:fre:forced", "s:cze:forced", "s:spa", "s:eng:sdh", "s:und", "s:cze:sdh", "s:eng", "s:ger")
	p, ok, err := Open(bytes.NewReader(f), Options{Rules: Rules{MaxTracks: 9, PreferredSubtitleLanguages: []string{"cze", "eng"}}})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, err := io.ReadAll(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(f) {
		t.Fatalf("length %d, want %d", len(got), len(f))
	}
	tr, err := ReadTracks(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	// before and after the Tracks content: the same bytes
	end := tr.Offset + tr.Length
	if !bytes.Equal(got[:tr.Offset], f[:tr.Offset]) || !bytes.Equal(got[end:], f[end:]) {
		t.Error("bytes outside the Tracks content changed")
	}
	var langs []string
	for _, e := range tr.Entries {
		def := "-"
		if e.Track.Default {
			def = "default"
		}
		langs = append(langs, e.Track.Type+":"+e.Track.Language+":"+def)
	}
	want := []string{"video:eng:default", "audio:eng:default", "subtitle:cze:default", "subtitle:cze:-", "subtitle:eng:-", "subtitle:eng:-", "subtitle:und:-", "subtitle:spa:-", "subtitle:ger:-"}
	if !reflect.DeepEqual(langs, want) {
		t.Errorf("got %v\nwant %v", langs, want)
	}
}

func TestNotNeeded(t *testing.T) {
	f := file("v", "a", "s:eng")
	if _, ok, err := Open(bytes.NewReader(f), Options{Rules: Rules{MaxTracks: 3}}); ok || err != nil {
		t.Error(ok, err)
	}
	if _, ok, err := Open(strings.NewReader("not a matroska file"), Options{Rules: Rules{MaxTracks: 1}, PlainText: true}); ok || err != nil {
		t.Error(ok, err)
	}
}

func TestFileReadsAcrossThePatch(t *testing.T) {
	f := NewFile(strings.NewReader("0123456789"), 3, []byte("abc"))
	if _, err := f.Seek(1, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	if string(got) != "12abc6789" {
		t.Errorf("got %q", got)
	}
	f.Seek(-3, io.SeekEnd)
	got, _ = io.ReadAll(f)
	if string(got) != "789" {
		t.Errorf("got %q", got)
	}
}

func TestVoidElement(t *testing.T) {
	for _, n := range []int64{2, 3, 128, 129, 5000} {
		v, err := voidElement(n)
		if err != nil || int64(len(v)) != n {
			t.Fatalf("%d: %d bytes, %v", n, len(v), err)
		}
		id, size, hn, err := elementHeader(v)
		if err != nil || id != idVoid || int64(hn)+size != n {
			t.Errorf("%d: id %x size %d header %d %v", n, id, size, hn, err)
		}
	}
	if _, err := voidElement(1); err == nil {
		t.Error("1 byte: no room")
	}
}

func TestLanguages(t *testing.T) {
	for _, c := range [][2]string{{"cze", "ces"}, {"cs", "ces"}, {"cs-CZ", "ces"}, {"ENG", "eng"}, {"und", "und"}} {
		if got := canonicalLanguage(c[0]); got != c[1] {
			t.Errorf("%s: %s, want %s", c[0], got, c[1])
		}
	}
}
