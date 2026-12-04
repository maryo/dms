package dms

import (
	"testing"

	"github.com/anacrolix/ffprobe"
)

func TestThumbnailResolution(t *testing.T) {
	video := func(w, h float64, sar string) *ffprobe.Info {
		st := map[string]interface{}{"codec_type": "video", "width": w, "height": h}
		if sar != "" {
			st["sample_aspect_ratio"] = sar
		}
		return &ffprobe.Info{Streams: []map[string]interface{}{st}}
	}
	for _, c := range []struct {
		info *ffprobe.Info
		want string
	}{
		{video(1920, 816, "1:1"), "160x68"},
		{video(720, 576, "26:25"), "160x123"}, // Oz: 13:10, not 5:4
		{video(1080, 1920, ""), "90x160"},
		{video(120, 90, ""), "120x90"}, // smaller: as it is
		{nil, ""},
	} {
		if got := thumbnailResolution(c.info, 160); got != c.want {
			t.Errorf("%v: %s, want %s", c.info, got, c.want)
		}
	}
}
