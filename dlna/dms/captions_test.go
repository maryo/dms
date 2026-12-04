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
	s := &Server{FS: files}
	p := &Profile{PreferredSubtitleLanguages: []string{"cze", "eng"}}
	var got []string
	for _, c := range s.captionsFor("show/e1.mkv", false, p) {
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
	if c := s.captionsFor("show/e10.mkv", false, p); len(c) != 1 || c[0].Path != "show/e10.srt" {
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

func TestPlainSRT(t *testing.T) {
	in := "1\r\n00:00:01,000 --> 00:00:02,000\r\n<i>kurzíva</i> <font color=\"#ff0\">žlutě</font> {\\an8}{\\i1}nahoře{\\i0}\r\n<B>a < b > c</B> & 3 <4 </i><c.yellow>vtt</c> <v Bob>ahoj <Ahoj> <br>\r\n"
	want := "1\r\n00:00:01,000 --> 00:00:02,000\r\nkurzíva žlutě nahoře\r\na < b > c & 3 <4 vtt ahoj <Ahoj> <br>\r\n"
	if got := string(plainSRT([]byte(in))); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestToUTF8(t *testing.T) {
	cp1250 := []byte{0xC8, 0x65, 0x9A, 0x74, 0x69, 0x6E, 0x61} // "Čeština"
	s := &Server{SubtitleFileCharset: "windows-1250"}
	if got, err := s.toUTF8(cp1250); err != nil || string(got) != "Čeština" {
		t.Errorf("windows-1250: %q %v", got, err)
	}
	if got, _ := s.toUTF8([]byte("Čeština")); string(got) != "Čeština" {
		t.Errorf("UTF-8 as it is: %q", got)
	}
	if got, _ := (&Server{}).toUTF8(cp1250); string(got) != string(cp1250) {
		t.Error("no fallback: as it is")
	}
	if _, err := (&Server{SubtitleFileCharset: "nonsense"}).toUTF8(cp1250); err == nil {
		t.Error("an unknown charset: error")
	}
}

func TestUTF16AndFromUTF8(t *testing.T) {
	utf16le := []byte{0xFF, 0xFE, 0x0C, 0x01, 'a', 0} // BOM, "Ča"
	if got, err := (&Server{}).toUTF8(utf16le); err != nil || string(got) != "Ča" {
		t.Errorf("UTF-16: %q %v", got, err)
	}
	got, name, err := fromUTF8([]byte("\xef\xbb\xbfČeština €✓"), "windows-1250")
	if err != nil || name != "windows-1250" || string(got) != "\xc8e\x9atina \x80?" {
		t.Errorf("to windows-1250: %q %s %v", got, name, err)
	}
	if got, name, _ := fromUTF8([]byte("x"), "UTF-8"); string(got) != "x" || name != "utf-8" {
		t.Errorf("to UTF-8: %q %s", got, name)
	}
}
