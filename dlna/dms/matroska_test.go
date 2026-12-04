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
	mkv := []SupportedFormat{{Containers: []string{"mkv"}}}
	for _, c := range []struct {
		p    Profile
		want string
	}{
		{Profile{Supported: mkv}, "matroska"},
		{Profile{Supported: []SupportedFormat{{Video: []VideoFormat{{Codec: "h264"}}}}}, "matroska"}, // any container
		{Profile{Supported: []SupportedFormat{{Containers: []string{"mp4", "ts"}}}}, "mpegts"},
		{Profile{Supported: mkv, Transcode: TranscodeSettings{SeekByBytes: true}}, "mpegts"},
	} {
		if got := c.p.transcodeContainer(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.p, got, c.want)
		}
	}
}
