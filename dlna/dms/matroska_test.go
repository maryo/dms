package dms

import (
	"strings"
	"testing"
)

func TestMatroskaSubtitleArgs(t *testing.T) {
	args := strings.Join(matroskaSubtitleArgs([]matroskaSubtitle{
		{file: "/c/a.srt", language: "ces"},
		{file: "/c/b.srt", forced: true},
		{stream: 4},
	}), " ")
	want := "-map 1:0 -c:s:0 srt -metadata:s:s:0 language=ces -disposition:s:0 default " +
		"-map 2:0 -c:s:1 srt -disposition:s:1 forced " +
		"-map 0:4 -c:s:2 copy -disposition:s:2 0"
	if args != want {
		t.Errorf("%s\nwant %s", args, want)
	}
}

func TestTranscodeContainer(t *testing.T) {
	for in, want := range map[string]string{"": "mpegts", "ts": "mpegts", "MKV": "matroska", "matroska": "matroska", "avi": "avi"} {
		if got := (&Profile{Transcode: TranscodeSettings{Container: in}}).transcodeContainer(); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	for _, c := range []struct {
		t   TranscodeSettings
		bad bool
	}{
		{TranscodeSettings{Container: "mkv"}, false},
		{TranscodeSettings{Container: "avi"}, true},
		{TranscodeSettings{Container: "mkv", SeekByBytes: true}, true},
	} {
		if err := (&Profile{Transcode: c.t}).validate(); (err != nil) != c.bad {
			t.Errorf("%+v: %v", c.t, err)
		}
	}
}
