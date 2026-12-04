package dms

import (
	"bytes"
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
	if got := p.muxRate(transcodePlan{transcodeVideo: true}); got != DefaultTranscodeMuxRateMbps*1e6 {
		t.Errorf("default %d", got)
	}
	bytes := &Profile{TranscodeSeek: "bytes"}
	if got := bytes.byteSeekPlan(transcodePlan{audio: 1, transcodeAudio: true}); !got.transcodeVideo || !got.transcodeAudio {
		t.Errorf("seeking by bytes: everything transcoded, %+v", got)
	}
	if got := p.byteSeekPlan(transcodePlan{audio: 1}); got.transcodeVideo || got.transcodeAudio {
		t.Errorf("seeking by time: as planned, %+v", got)
	}
}
