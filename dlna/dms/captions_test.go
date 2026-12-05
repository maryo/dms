package dms

import (
	"encoding/binary"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf16"

	"github.com/anacrolix/ffprobe"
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
	s := &Server{SubtitleFallbackCharset: "windows-1250"}
	if got, err := s.toUTF8(cp1250); err != nil || string(got) != "Čeština" {
		t.Errorf("windows-1250: %q %v", got, err)
	}
	if got, _ := s.toUTF8([]byte("Čeština")); string(got) != "Čeština" {
		t.Errorf("UTF-8 as it is: %q", got)
	}
	if got, _ := (&Server{}).toUTF8(cp1250); string(got) != string(cp1250) {
		t.Error("no fallback: as it is")
	}
	if _, err := (&Server{SubtitleFallbackCharset: "nonsense"}).toUTF8(cp1250); err == nil {
		t.Error("an unknown charset: error")
	}
}

func TestUTF16AndFromUTF8(t *testing.T) {
	utf16le := []byte{0xFF, 0xFE, 0x0C, 0x01, 'a', 0} // BOM, "Ča"
	if got, err := (&Server{}).toUTF8(utf16le); err != nil || string(got) != "Ča" {
		t.Errorf("UTF-16: %q %v", got, err)
	}
	text := "1\r\n00:00:01,000 --> 00:00:02,000\r\nČeština, ať žije!\r\n"
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		var noBOM []byte
		for _, u := range utf16.Encode([]rune(text)) {
			noBOM = order.AppendUint16(noBOM, u)
		}
		s := &Server{SubtitleFallbackCharset: "windows-1250"}
		if got, err := s.toUTF8(noBOM); err != nil || string(got) != text {
			t.Errorf("UTF-16 %v without BOM: %q %v", order, got, err)
		}
		if want := map[binary.AppendByteOrder]string{binary.LittleEndian: "UTF-16LE", binary.BigEndian: "UTF-16BE"}[order]; s.subtitleCharset(noBOM) != want {
			t.Errorf("UTF-16 %v without BOM for ffmpeg: %q", order, s.subtitleCharset(noBOM))
		}
	}
	cp1250 := []byte("1\r\n00:00:01,000 --> 00:00:02,000\r\n\xc8e\x9atina\r\n")
	if _, ok := utf16Order(cp1250); ok {
		t.Error("windows-1250 taken for UTF-16")
	}
	if c := (&Server{SubtitleFallbackCharset: "windows-1250"}).subtitleCharset(cp1250); c != "windows-1250" {
		t.Errorf("windows-1250 for ffmpeg: %q", c)
	}
	got, name, err := fromUTF8([]byte("\xef\xbb\xbfČeština €"), "windows-1250")
	if err != nil || name != "windows-1250" || string(got) != "\xc8e\x9atina \x80" {
		t.Errorf("to windows-1250: %q %s %v", got, name, err)
	}
	// characters it hasn't: UTF-8, as it is
	if got, name, err := fromUTF8([]byte("Čeština 中文"), "windows-1250"); err != nil || name != "utf-8" || string(got) != "Čeština 中文" {
		t.Errorf("to windows-1250, not all in it: %q %s %v", got, name, err)
	}
	if got, name, _ := fromUTF8([]byte("x"), "UTF-8"); string(got) != "x" || name != "utf-8" {
		t.Errorf("to UTF-8: %q %s", got, name)
	}
}

func TestCaptionURL(t *testing.T) {
	s := &Server{}
	video := "TV Shows/Yellowstone/Yellowstone - Season 01 [2018] 1080p BDRip x265 TrueHD 5.1 Kira [SEV]/Yellowstone - S01.E01 - Daybreak.mkv"
	u := s.captionURL("192.168.1.10:1338", video, 1, "samsung-ue55h6200 + All TVs", "srt")
	if len(u) > 100 || !strings.HasSuffix(u, "/Yellowstone-S01.E01-Daybreak.srt") {
		t.Errorf("not short: %s", u)
	}
	if again := s.captionURL("192.168.1.10:1338", video, 1, "samsung-ue55h6200 + All TVs", "srt"); again != u {
		t.Errorf("not the same: %s, %s", u, again)
	}
	if v, n, p, ok := s.subtitleRequest(httptest.NewRequest("GET", u, nil)); !ok || v != video || n != 1 || p != "samsung-ue55h6200 + All TVs" {
		t.Errorf("%s: %q %d %q %v", u, v, n, p, ok)
	}
	if _, _, _, ok := (&Server{}).subtitleRequest(httptest.NewRequest("GET", u, nil)); ok {
		t.Error("a token of before a restart found")
	}
	for in, want := range map[string]string{"Čeština, ať žije!": "Cestina-at-zije", "1923": "1923", "中文": "subtitles", "a  -  b": "a-b"} {
		if got := urlName(in, 40); got != want {
			t.Errorf("urlName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := urlName(strings.Repeat("ab ", 30), 10); got != "ab-ab-ab-a" {
		t.Errorf("cut: %q", got)
	}
	// as URLs were before
	if v, n, p, ok := s.subtitleRequest(httptest.NewRequest("GET", "/subtitle?n=2&path=a%2Fb.mkv&profile=x", nil)); !ok || v != "a/b.mkv" || n != 2 || p != "x" {
		t.Errorf("query: %q %d %q %v", v, n, p, ok)
	}
}

// infoFFProbeCache gives every file the same ffprobe results.
type infoFFProbeCache struct{ info *ffprobe.Info }

func (infoFFProbeCache) Set(interface{}, interface{}) {}

func (c infoFFProbeCache) Get(interface{}) (interface{}, bool) { return c.info, true }

func TestCaptionsOrder(t *testing.T) {
	files := fstest.MapFS{
		"v.mkv":    {Data: []byte("x")},
		"v.srt":    {Data: []byte("x")}, // untagged
		"v.es.srt": {Data: []byte("x")},
	}
	info := &ffprobe.Info{Streams: []map[string]interface{}{
		{"index": float64(2), "codec_type": "subtitle", "codec_name": "subrip", "tags": map[string]interface{}{"language": "cze"}},
		{"index": float64(3), "codec_type": "subtitle", "codec_name": "subrip", "tags": map[string]interface{}{"language": "spa"}},
	}}
	s := &Server{FS: files, FFProbeCache: infoFFProbeCache{info}}
	p := &Profile{PreferredSubtitleLanguages: []string{"cze", "eng"}}
	var got []string
	for _, c := range s.captionsFor("v.mkv", true, p) {
		got = append(got, fmt.Sprintf("%s:%v:%s", c.Path, c.Embedded, c.Language))
	}
	// the file before the embedded Czech ones; the Spanish ones last, the
	// file's first
	want := []string{"v.srt:false:", "v.mkv:true:ces", "v.es.srt:false:spa", "v.mkv:true:spa"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%v\nwant %v", got, want)
	}
}

func TestCacheFileName(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"/TV Shows/Sex Education/S04E01 - Žádný úkol.mkv", "2dc163ca6300f188a75c70bf"}: "S04E01-Zadny-ukol-2dc163ca6300f188a75c70bf.srt",
		{"/media/Movie.cs.srt", "burn-a51e9ce50058"}:                                    "Movie.cs-burn-a51e9ce50058.srt",
		{"/media/!!!.mkv", "0011"}:                                                      "subtitles-0011.srt",
	} {
		if got := cacheFileName(in[0], in[1], "srt"); got != want {
			t.Errorf("cacheFileName(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}
