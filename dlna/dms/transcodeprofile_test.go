package dms

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/anacrolix/dms/dlna"
)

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
