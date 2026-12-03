package remux

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func streams(spec ...string) []Stream {
	// "v", "a", "s:eng", "s:cze:forced", "t"
	var ret []Stream
	for i, sp := range spec {
		parts := strings.Split(sp, ":")
		s := Stream{Index: i}
		switch parts[0] {
		case "v":
			s.Type = "video"
		case "a":
			s.Type = "audio"
		case "s":
			s.Type = "subtitle"
		case "t":
			s.Type = "attachment"
		case "d":
			s.Type = "data"
		}
		if len(parts) > 1 {
			s.Language = parts[1]
		}
		s.Forced = len(parts) > 2 && parts[2] == "forced"
		ret = append(ret, s)
	}
	return ret
}

func indexes(p Plan) []int {
	var ret []int
	for _, s := range p.Keep {
		ret = append(ret, s.Index)
	}
	return ret
}

func TestNotNeeded(t *testing.T) {
	in := streams("v", "a", "s:eng", "s:fre")
	if _, needed := MakePlan(in, Rules{MaxTracks: 4}); needed {
		t.Error("4 tracks, limit 4: no copy")
	}
	if _, needed := MakePlan(in, Rules{}); needed {
		t.Error("no limit: no copy")
	}
}

func TestOrderAndCut(t *testing.T) {
	//            0    1    2        3        4        5                6        7    8
	in := streams("v", "a", "s:eng", "s:fre", "s:ces", "s:spa:forced", "s:und", "t", "d")
	p, needed := MakePlan(in, Rules{MaxTracks: 5, PreferredSubtitleLanguages: []string{"cze", "eng"}})
	if !needed {
		t.Fatal("6 tracks, limit 5: copy")
	}
	// media, then forced, cze (as ces), eng; fre and und cut; attachment kept, data dropped
	if got, want := indexes(p), []int{0, 1, 5, 4, 2, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
	if p.DefaultSubtitle != 1 {
		t.Errorf("default subtitle %d, want 1 (the Czech one)", p.DefaultSubtitle)
	}
}

func TestRestInFileOrder(t *testing.T) {
	in := streams("v", "a", "s:fre", "s:", "s:ger", "s:eng")
	p, _ := MakePlan(in, Rules{MaxTracks: 5, PreferredSubtitleLanguages: []string{"eng"}})
	if got, want := indexes(p), []int{0, 1, 5, 2, 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}

func TestNoPreferredLanguage(t *testing.T) {
	in := streams("v", "a", "s:fre", "s:ger")
	p, _ := MakePlan(in, Rules{MaxTracks: 3, PreferredSubtitleLanguages: []string{"cze"}})
	if p.DefaultSubtitle != -1 {
		t.Errorf("default subtitle %d, want none", p.DefaultSubtitle)
	}
}

func TestFFmpegArgs(t *testing.T) {
	in := streams("v", "a", "s:eng", "s:fre", "s:cze", "s:ger:forced")
	p, _ := MakePlan(in, Rules{MaxTracks: 4, PreferredSubtitleLanguages: []string{"cze"}})
	got := strings.Join(p.FFmpegArgs("in.mkv", "out.mkv"), " ")
	want := "-nostdin -hide_banner -loglevel error -y -i in.mkv -map 0:0 -map 0:1 -map 0:5 -map 0:4" +
		" -c copy -map_metadata 0 -map_chapters 0 -disposition:s:0 forced -disposition:s:1 default -f matroska out.mkv"
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestStreamsFromProbe(t *testing.T) {
	got := StreamsFromProbe([]map[string]interface{}{
		{"index": float64(0), "codec_type": "video"},
		{"index": float64(1), "codec_type": "subtitle", "tags": map[string]interface{}{"language": "cze"},
			"disposition": map[string]interface{}{"forced": float64(1)}},
		// as ffprobe.Run gives them
		{"index": json.Number("5"), "codec_type": "subtitle",
			"disposition": map[string]interface{}{"forced": json.Number("1")}},
	})
	want := []Stream{{Index: 0, Type: "video"}, {Index: 1, Type: "subtitle", Language: "cze", Forced: true},
		{Index: 5, Type: "subtitle", Forced: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestRulesKey(t *testing.T) {
	a := Rules{MaxTracks: 32, PreferredSubtitleLanguages: []string{"cze", "eng"}}
	b := Rules{MaxTracks: 32, PreferredSubtitleLanguages: []string{"ces", "ENG"}}
	if a.Key() != b.Key() {
		t.Errorf("%q != %q", a.Key(), b.Key())
	}
}
