package dms

import (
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
	p := &Profile{PreferredSubtitleLanguages: []string{"cze", "eng"}}
	for _, c := range []struct {
		name    string
		streams []map[string]interface{}
		want    int
	}{
		{"only English PGS", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng")}, 2},
		{"Czech PGS before English", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng"), sub(3, "hdmv_pgs_subtitle", "cze")}, 3},
		{"no image subtitles", []map[string]interface{}{sub(2, "subrip", "eng")}, -1},
	} {
		if got := s.imageSubtitleToBurnIn("v.mkv", c.streams, p); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// Czech text subtitles next to it beat English image ones
	files["v.cs.srt"] = &fstest.MapFile{Data: []byte("x")}
	if got := s.imageSubtitleToBurnIn("v.mkv", []map[string]interface{}{sub(2, "hdmv_pgs_subtitle", "eng")}, p); got != -1 {
		t.Errorf("Czech text file and English PGS: %d, want none", got)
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
