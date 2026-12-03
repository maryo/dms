package dms

import (
	"reflect"
	"testing"
	"testing/fstest"
)

func TestCaptionsFor(t *testing.T) {
	files := fstest.MapFS{}
	for _, name := range []string{
		"show/e1.mkv", "show/e1.srt", "show/e1.en.srt", "show/e1.cze.forced.srt", "show/e1.Czech.srt",
		"show/e1.ger.ass", "show/e1.cs.sdh.srt", "show/e1.notes.txt", "show/e10.srt", "show/e1.sub",
	} {
		files[name] = &fstest.MapFile{Data: []byte("x")}
	}
	s := &Server{FS: files, PreferredSubtitleLanguages: []string{"cze", "eng"}}
	var got []string
	for _, c := range s.captionsFor("show/e1.mkv") {
		got = append(got, c.Path+" "+c.Language)
	}
	want := []string{
		"show/e1.Czech.srt ces",      // preferred, full
		"show/e1.cs.sdh.srt ces",     // preferred, SDH
		"show/e1.cze.forced.srt ces", // preferred, forced
		"show/e1.en.srt eng",         // the second preferred
		"show/e1.srt ",               // untagged
		"show/e1.ger.ass deu",        // the others
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if c := s.captionsFor("show/e10.mkv"); len(c) != 1 || c[0].Path != "show/e10.srt" {
		t.Errorf("e10: %+v", c)
	}
}

func TestLanguageTag(t *testing.T) {
	for tag, want := range map[string]string{"cs": "ces", "cze": "ces", "ces": "ces", "czech": "ces", "eng": "eng", "und": "und"} {
		if got, ok := languageTag(tag); !ok || got != want {
			t.Errorf("%s: %s %v, want %s", tag, got, ok, want)
		}
	}
	for _, tag := range []string{"notes", "1080p", "x"} {
		if got, ok := languageTag(tag); ok {
			t.Errorf("%s: %s, want no language", tag, got)
		}
	}
}
