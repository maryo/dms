package dms

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/anacrolix/dms/dlna"
)

func TestVideoFormatPlays(t *testing.T) {
	samsung := []VideoFormat{{Codec: "h264"}, {Codec: "hevc", Profiles: []string{"Main"}}, {Codec: "hevc", Profiles: []string{"Main 10"}, MaxLevel: 93}}
	plays := func(codec, profile string, level int) bool {
		for _, f := range samsung {
			if f.plays(codec, profile, level) {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		codec, profile string
		level          int
		want           bool
	}{
		{"h264", "High", 41, true},
		{"hevc", "Main", 120, true},
		{"hevc", "Main 10", 93, true},
		{"hevc", "Main 10", 120, false},
		{"vp9", "Profile 0", 0, false},
	} {
		if got := plays(c.codec, c.profile, c.level); got != c.want {
			t.Errorf("%s %s %d: %v, want %v", c.codec, c.profile, c.level, got, c.want)
		}
	}
}

func TestDLNAProfileName(t *testing.T) {
	for _, c := range []struct {
		plan transcodePlan
		want string
	}{
		{transcodePlan{audioCodec: "aac"}, "AVC_TS_MP_HD_AAC_MULT5_ISO"},
		{transcodePlan{audioCodec: "eac3"}, "AVC_TS_MP_HD_AC3_ISO"},
		{transcodePlan{audioCodec: "dts", transcodeAudio: true, audioArgs: DefaultTranscodeAudioArgs}, "AVC_TS_MP_HD_AC3_ISO"}, // to AC3 by default
		{transcodePlan{audioCodec: "opus"}, ""},
	} {
		if got := c.plan.dlnaProfileName(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.plan, got, c.want)
		}
	}
}

func TestSetTimeSeekRange(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set(dlna.TimeSeekRangeDomain, "npt=600-/*")
	setTimeSeekRange(w, dlna.NPTRange{Start: 600 * time.Second}, 3000500*time.Millisecond)
	if got := w.Header()["TimeSeekRange.dlna.org"]; len(got) != 1 || got[0] != "npt=600.000-3000.500/3000.500" {
		t.Errorf("TimeSeekRange %q", got)
	}
	if len(w.Header()["Timeseekrange.dlna.org"]) != 0 {
		t.Error("the /* one still there")
	}
	if got := w.Header()["X-AvailableSeekRange"]; len(got) != 1 || got[0] != "1 npt=0.000-3000.500" {
		t.Errorf("X-AvailableSeekRange %q", got)
	}
}

func TestTranscodeFormat(t *testing.T) {
	for in, bad := range map[string]bool{"": false, "ts": false, "TS-Bytes": false, "mkv": true, "avi": true} {
		if err := (&Profile{Transcode: TranscodeSettings{Format: in}}).validate(); (err != nil) != bad {
			t.Errorf("%q: %v", in, err)
		}
	}
	if !(&Profile{Transcode: TranscodeSettings{Format: "ts-bytes"}}).seeksByBytes() || (&Profile{}).seeksByBytes() {
		t.Error("seeksByBytes")
	}
}
