package dms

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestImageSubtitleToBurnIn(t *testing.T) {
	sub := func(i int, codec, lang string) map[string]interface{} {
		return map[string]interface{}{"index": float64(i), "codec_type": "subtitle", "codec_name": codec,
			"tags": map[string]interface{}{"language": lang}}
	}
	files := fstest.MapFS{"v.mkv": {Data: []byte("x")}}
	s := &Server{FS: files, NoProbe: true}
	p := &Profile{PreferredSubtitleLanguages: []string{"cze", "eng"}, Transcode: TranscodeSettings{BurnInSubtitles: "image"}}
	for _, c := range []struct {
		name    string
		streams []map[string]interface{}
		want    int
	}{
		{"only English PGS", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng")}, 2},
		{"Czech PGS before English", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng"), sub(3, "hdmv_pgs_subtitle", "cze")}, 3},
		{"no image subtitles", []map[string]interface{}{sub(2, "subrip", "eng")}, -1},
		{"a language not wanted", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "spa")}, -1},
	} {
		if got, _ := s.subtitlesToBurnIn("v.mkv", c.streams, p); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// Czech text subtitles next to it beat English image ones
	files["v.cs.srt"] = &fstest.MapFile{Data: []byte("x")}
	if got, text := s.subtitlesToBurnIn("v.mkv", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng")}, p); got != -1 || text != nil {
		t.Errorf("Czech text file and English PGS: %d %v, want none", got, text)
	}
	// "all": the Czech text file burnt in
	p.Transcode.BurnInSubtitles = "all"
	if got, text := s.subtitlesToBurnIn("v.mkv", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng")}, p); got != -1 || text == nil || text.Path != "v.cs.srt" {
		t.Errorf("all, Czech text file and English PGS: %d %+v", got, text)
	}
	// "all": English PGS over a Spanish text file
	delete(files, "v.cs.srt")
	files["v.es.srt"] = &fstest.MapFile{Data: []byte("x")}
	if got, text := s.subtitlesToBurnIn("v.mkv", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng")}, p); got != 2 || text != nil {
		t.Errorf("all, Spanish text file and English PGS: %d %+v", got, text)
	}
	// "all": none in a language wanted
	if got, text := s.subtitlesToBurnIn("v.mkv", nil, p); got != -1 || text != nil {
		t.Errorf("all, Spanish text file alone: %d %+v", got, text)
	}
	p.Transcode.BurnInSubtitles = "none"
	files["v.cs.srt"] = &fstest.MapFile{Data: []byte("x")}
	if got, text := s.subtitlesToBurnIn("v.mkv", nil, p); got != -1 || text != nil {
		t.Errorf("none: %d %+v", got, text)
	}
}

func TestSubtitlesFilter(t *testing.T) {
	for in, want := range map[string]string{
		`/cache/burn-1.srt`:       `subtitles='filename=/cache/burn-1.srt:force_style=FontSize=22.0'`,
		`D:/floe-dlna/burn-1.srt`: `subtitles='filename=D\:/floe-dlna/burn-1.srt:force_style=FontSize=22.0'`,
	} {
		if got, err := subtitlesFilterOf(in, DefaultBurnInTextSize); err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", in, got, err, want)
		}
	}
	if _, err := subtitlesFilterOf("/it's.srt", 5); err == nil {
		t.Error("a quote taken")
	}
}

func TestBurnInTextArgs(t *testing.T) {
	dir := t.TempDir()
	files := fstest.MapFS{"v.cs.srt": {Data: []byte("1\r\n00:00:01,000 --> 00:00:02,000\r\n<i>Ahoj</i> <c.yellow>Jano</c>\r\n")}}
	s := &Server{FS: files, SubtitleCachePath: dir, Logger: testLogger()}
	c := caption{Path: "v.cs.srt", Format: "srt", Language: "cze"}
	args := strings.Join(s.profileTranscodeArgs("/v.mkv", transcodePlan{video: 0, audio: 1, burnIn: -1, burnText: &c, burnTextSize: DefaultBurnInTextSize, transcodeVideo: true, transcodeAudio: true}, 601600*time.Millisecond, 0, 10e6), " ")
	for _, want := range []string{"-copyts -ss 0:10:01.6 -i /v.mkv -filter_complex [0:0]subtitles='filename=" + filepath.ToSlash(dir) + "/v.cs-burn-", ".srt:force_style=FontSize=22.0'[out] -map [out] -map 0:1"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in\n%s", want, args)
		}
	}
	burnt, _ := filepath.Glob(filepath.Join(dir, "*-burn-*.srt"))
	if data, err := os.ReadFile(burnt[0]); err != nil || !strings.Contains(string(data), "<i>Ahoj</i> Jano\r\n") {
		t.Errorf("burnt in: %q %v", data, err)
	}
	if strings.Count(args, "-i ") != 1 || strings.Contains(args, "output_ts_offset") {
		t.Errorf("a second input, or output_ts_offset:\n%s", args)
	}
}

func TestBurnInArgs(t *testing.T) {
	s := &Server{}
	args := strings.Join(s.profileTranscodeArgs("/v.mkv", transcodePlan{video: 0, audio: 1, burnIn: 3, transcodeVideo: true, transcodeAudio: true}, 601600*time.Millisecond, 0, 10e6), " ")
	for _, want := range []string{"-copyts -ss 0:10:01.6 -i /v.mkv -ss 0:09:51.6 -i /v.mkv", "[1:3][0:0]scale2ref", "-map 0:1"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in\n%s", want, args)
		}
	}
	if strings.Contains(args, "output_ts_offset") {
		t.Errorf("output_ts_offset with -copyts:\n%s", args)
	}
}
