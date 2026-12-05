package dms

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"
)

func TestParseByteRange(t *testing.T) {
	for _, c := range []struct {
		h          string
		start, end int64
		ok         bool
	}{
		{"bytes=0-", 0, 999, true},
		{"bytes=500-599", 500, 599, true},
		{"bytes=900-5000", 900, 999, true},
		{"bytes=1000-", 0, 0, false}, // past the end
		{"bytes=-100", 0, 0, false},  // suffix ranges: not asked by renderers
		{"bytes=1-2,5-6", 0, 0, false},
		{"items=0-", 0, 0, false},
	} {
		s, e, ok := parseByteRange(c.h, 1000)
		if ok != c.ok || ok && (s != c.start || e != c.end) {
			t.Errorf("%s: %d-%d %v", c.h, s, e, ok)
		}
	}
}

func TestByteSeekSizeAndTime(t *testing.T) {
	rate := int64(25e6) // 3 125 000 bytes a second
	size := byteSeekSize(rate, time.Minute)
	if size%tsPacket != 0 || size > 187_500_000 || size < 187_500_000-tsPacket {
		t.Errorf("size %d", size)
	}
	if got := byteSeekTime(rate, size/2); got < 29900*time.Millisecond || got > 30*time.Second {
		t.Errorf("middle at %v", got)
	}
}

func TestPadNullPackets(t *testing.T) {
	var b bytes.Buffer
	padNullPackets(&b, 2*tsPacket+10)
	if b.Len() != 2*tsPacket+10 || b.Bytes()[0] != 0x47 || b.Bytes()[tsPacket+1] != 0x1F {
		t.Errorf("%d bytes, % x", b.Len(), b.Bytes()[:4])
	}
}

func TestProfileMuxRate(t *testing.T) {
	p := &Profile{}
	for _, c := range []struct{ source, want int64 }{
		{0, 6e6},                // unknown: the minimum
		{1_286_112, 6_001_856},  // Klip A: just over the minimum
		{2_231_346, 10_412_948}, // The Anarchists: video capped at 7.8
		{10e6, 40e6},            // the maximum
	} {
		if got := muxRate(p, transcodePlan{bitrate: c.source}); got != c.want {
			t.Errorf("source %d: %d, want %d", c.source, got, c.want)
		}
	}
	if got := muxRate((&Profile{Transcode: TranscodeSettings{MuxRateMbps: 25}}), transcodePlan{bitrate: 5e6}); got != 25e6 {
		t.Errorf("fixed: %d", got)
	}
	if got := muxRate((&Profile{Transcode: TranscodeSettings{VideoRateFactor: 3, MuxRateMinMbps: 2}}), transcodePlan{bitrate: 2e6}); got != 8e6 {
		t.Errorf("profile's factor and minimum: %d", got)
	}
	bytes := &Profile{Transcode: TranscodeSettings{Format: "ts-bytes"}}
	if got := byteSeekPlan(bytes, transcodePlan{audio: 1, transcodeAudio: true}); !got.transcodeVideo || !got.transcodeAudio {
		t.Errorf("seeking by bytes: everything transcoded, %+v", got)
	}
	if got := byteSeekPlan(p, transcodePlan{audio: 1}); got.transcodeVideo || got.transcodeAudio {
		t.Errorf("seeking by time: as planned, %+v", got)
	}
}

func TestTranscodeLogPath(t *testing.T) {
	for _, c := range [][3]string{
		{"/logs/[tsname]", "profile/Video.mkv", "/logs/profile/Video.mkv"},
		{"/logs/[tsname].log", "profile/Video.mkv", "/logs/profile/Video.mkv.log"},
		{"", "profile/Video.mkv", ""},
	} {
		if got := transcodeLogPath(c[0], c[1]); got != filepath.FromSlash(c[2]) && got != c[2] {
			t.Errorf("transcodeLogPath(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
