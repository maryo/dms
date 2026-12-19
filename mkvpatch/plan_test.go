package mkvpatch

import (
	"bytes"
	"fmt"
	"io"
	"reflect"
	"testing"
)

func TestAudioAndDefaults(t *testing.T) {
	original := Rules{
		PreferOriginalAudio:        true,
		AvoidedAudioLanguages:      []string{"cze", "slo", "rus", "ukr"},
		PreferredSubtitleLanguages: []string{"cze", "eng"},
	}
	a := func(lang, name string) Track { return Track{Type: "audio", Language: lang, Name: name, Default: true} }
	s := func(lang string, forced bool) Track {
		return Track{Type: "subtitle", Language: lang, Forced: forced, Default: false}
	}
	for _, c := range []struct {
		name     string
		tracks   []Track
		rules    Rules
		keep     []int
		audio    int // the default audio track
		subtitle int // the default subtitle track
	}{
		{
			"named original, Czech dubbing avoided",
			[]Track{{Type: "video"}, a("cze", "čeština"), a("eng", "angličtina [Originál]"), s("cze", true), s("eng", true)},
			original, []int{0, 2, 1, 3, 4}, 2,
			4, // English audio: no full Czech ones; the English forced ones
		},
		{
			"flagged original before named",
			[]Track{a("por", "Original"), {Type: "audio", Language: "eng", Original: true}},
			original, []int{1, 0}, 1, -1,
		},
		{
			"V.O.",
			[]Track{a("spa", "Español"), a("nob", "Noruego [V.O.]")},
			original, []int{1, 0}, 1, -1,
		},
		{
			"avoided only",
			[]Track{a("cze", ""), a("ita", ""), s("cze", false)},
			Rules{AvoidedAudioLanguages: []string{"cze"}}, []int{1, 0, 2}, 1, -1,
		},
		{
			"dubbing preferred over the original",
			[]Track{a("eng", "Original"), a("cze", "")},
			Rules{PreferredAudioLanguages: []string{"cze"}}, []int{1, 0}, 1, -1,
		},
		{
			"Czech audio: no full Czech subtitles, nor English",
			[]Track{a("cze", ""), s("eng", false), s("cze", false), s("cze", true)},
			Rules{PreferredSubtitleLanguages: []string{"cze", "eng"}}, []int{0, 2, 3, 1}, -1, 3,
		},
		{
			"Korean audio: Czech subtitles",
			[]Track{a("kor", ""), s("eng", false), s("cze", false)},
			Rules{PreferredSubtitleLanguages: []string{"cze", "eng"}}, []int{0, 2, 1}, -1, 2,
		},
		{
			"English audio, English subtitles preferred first: none",
			[]Track{a("eng", ""), s("eng", false), s("cze", false)},
			Rules{PreferredSubtitleLanguages: []string{"eng", "cze"}}, []int{0, 1, 2}, -1, -1,
		},
		{
			"the audio heard as the file says",
			[]Track{{Type: "audio", Language: "cze"}, a("eng", ""), s("eng", false), s("cze", false)},
			Rules{PreferredSubtitleLanguages: []string{"cze", "eng"}}, []int{0, 1, 3, 2}, -1, 3,
		},
	} {
		p, _ := MakePlan(c.tracks, c.rules)
		if !reflect.DeepEqual(p.Keep, c.keep) || p.DefaultAudio != c.audio || p.DefaultSubtitle != c.subtitle {
			t.Errorf("%s: got %v, audio %d, subtitle %d; want %v, %d, %d", c.name, p.Keep, p.DefaultAudio, p.DefaultSubtitle, c.keep, c.audio, c.subtitle)
		}
	}
}

func TestPlanNeeded(t *testing.T) {
	eng := Track{Type: "audio", Language: "eng", Default: true}
	cze := Track{Type: "audio", Language: "cze"}
	if _, needed := MakePlan([]Track{cze, eng}, Rules{}); needed {
		t.Error("no rules: needed")
	}
	if _, needed := MakePlan([]Track{eng, cze}, Rules{AvoidedAudioLanguages: []string{"cze"}}); needed {
		t.Error("as it is: needed")
	}
	if _, needed := MakePlan([]Track{cze, eng}, Rules{AvoidedAudioLanguages: []string{"cze"}}); !needed {
		t.Error("to change: not needed")
	}
}

func TestNamedOriginal(t *testing.T) {
	for name, want := range map[string]bool{
		"English [Original]": true, "angličtina [Originál]": true, "ORYGINAŁ": true,
		"Оригинал": true, "Noruego [V.O.]": true, "V.O.": true, "versione originale": true,
		"Czech": false, "DEV.O.": false, "VO": false, "": false,
	} {
		if namedOriginal(name) != want {
			t.Errorf("%q: %t", name, !want)
		}
	}
}

func TestAudioReordered(t *testing.T) {
	f := file("v", "a:cze", "a:eng", "s:cze")
	p, ok, err := Open(bytes.NewReader(f), Options{Rules: Rules{AvoidedAudioLanguages: []string{"cze"}}})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, _ := io.ReadAll(p)
	if len(got) != len(f) {
		t.Fatalf("length %d, want %d", len(got), len(f))
	}
	tr, err := ReadTracks(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	var tracks []Track
	for _, e := range tr.Entries {
		tracks = append(tracks, e.Track)
	}
	want := []Track{
		{Type: "video", Language: "eng", Default: true},
		{Type: "audio", Language: "eng", Default: true},
		{Type: "audio", Language: "cze"},
		{Type: "subtitle", Language: "cze", Default: true}, // as it was
	}
	if !reflect.DeepEqual(tracks, want) {
		t.Errorf("got %+v\nwant %+v", tracks, want)
	}
}

// A file whose Tracks hasn't room for the flags written out, but a Void
// element after it.
func TestPatchTakesTheVoidAfter(t *testing.T) {
	var entries [][]byte
	for i, s := range []string{"v", "a:cze", "a:cze", "a:cze", "a:eng"} {
		entries = append(entries, entry(byte(i+1), s))
	}
	seg := bytes.Join([][]byte{
		el(idTracks, entries...),
		el(idVoid, make([]byte, 40)),
		el(idCluster, el(0xE7, []byte{0}), el(0xA3, []byte("block data"))),
	}, nil)
	head := el(idEBML, el(0x4282, []byte("matroska")))
	segHead := append(encodeID(idSegment), 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	f := bytes.Join([][]byte{head, segHead, seg}, nil)
	p, ok, err := Open(bytes.NewReader(f), Options{Rules: Rules{AvoidedAudioLanguages: []string{"cze"}}})
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, _ := io.ReadAll(p)
	if len(got) != len(f) {
		t.Fatalf("length %d, want %d", len(got), len(f))
	}
	tr, err := ReadTracks(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	var defaults []string
	for _, e := range tr.Entries {
		defaults = append(defaults, fmt.Sprintf("%s:%t", e.Track.Language, e.Track.Default))
	}
	want := []string{"eng:true", "eng:true", "cze:false", "cze:false", "cze:false"}
	if !reflect.DeepEqual(defaults, want) {
		t.Errorf("got %v, want %v", defaults, want)
	}
	if c := bytes.Index(got, encodeID(idCluster)); c < 0 || !bytes.Equal(got[c:], f[c:]) {
		t.Error("the cluster moved or changed")
	}
}
