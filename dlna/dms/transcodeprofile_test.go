package dms

import "testing"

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

func TestTranscodeSwitch(t *testing.T) {
	on, off := true, false
	for _, c := range []struct {
		server  bool
		profile *bool
		want    bool
	}{{false, nil, false}, {true, nil, true}, {false, &on, true}, {true, &off, false}} {
		s := &Server{Transcode: c.server}
		if got := s.transcodes(&Profile{Transcode: c.profile}); got != c.want {
			t.Errorf("server %v profile %v: %v", c.server, c.profile, got)
		}
	}
}
