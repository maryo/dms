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

func TestTranscodeFormat(t *testing.T) {
	for in, want := range map[string]string{"": "mpegts", "ts": "mpegts", "ts-bytes": "mpegts", "MKV": "matroska"} {
		if got := (&Profile{Transcode: TranscodeSettings{Format: in}}).transcodeContainer(); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	for in, bad := range map[string]bool{"": false, "ts-bytes": false, "mkv": false, "matroska": true, "avi": true} {
		if err := (&Profile{Transcode: TranscodeSettings{Format: in}}).validate(); (err != nil) != bad {
			t.Errorf("%q: %v", in, err)
		}
	}
	if !(&Profile{Transcode: TranscodeSettings{Format: "ts-bytes"}}).seeksByBytes() || (&Profile{}).seeksByBytes() {
		t.Error("seeksByBytes")
	}
}
