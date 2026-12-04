package dms

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

var now = time.Now

func TestLoadProfiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("samsung.json", `{
		// comments allowed
		"Name": "Samsung",
		"Match": {"UserAgent": "SEC_HHP_"},
		"MaxTracks": 32,
		"Supported": [{"Containers": ["*"], "Video": [{"Codec": "h264"}], "Audio": ["ac3"]}],
	}`)
	write("samsung.local.json", `{"Name": "Samsung", "MaxTracks": 30, "Match": {"ModelName": "^UE55"}}`)
	write("more.json", `[{"Name": "Other", "Match": {"UserAgent": "Other"}, "PlainSubtitles": true},
		{"Name": "Broken", "Match": {"UserAgent": "x"}, "Video": []}]`)
	defaults := []byte(`{"PreferredSubtitleLanguages": ["cze"], "Transcode": true, "MaxTracks": 99}`)

	def, profiles, err := LoadProfiles(dir, defaults)
	if err == nil || !strings.Contains(err.Error(), `"Broken"`) || !strings.Contains(err.Error(), `unknown field "Video"`) {
		t.Errorf("error %v, want the broken profile's unknown field", err)
	}
	if def.MaxTracks != 99 || !def.Transcode || len(def.PreferredSubtitleLanguages) != 1 {
		t.Errorf("default %+v", def)
	}
	if len(profiles) != 2 || profiles[0].Name != "Other" || profiles[1].Name != "Samsung" {
		t.Fatalf("profiles %+v", profiles)
	}
	s := profiles[1]
	if s.MaxTracks != 30 || !s.Transcode || s.PreferredSubtitleLanguages[0] != "cze" ||
		s.Match.UserAgent != "SEC_HHP_" || s.Match.ModelName != "^UE55" || len(s.Supported) != 1 {
		t.Errorf("merged %+v", s)
	}
	if o := profiles[0]; !o.PlainSubtitles || o.MaxTracks != 99 {
		t.Errorf("other %+v", o)
	}

	if _, _, err := LoadProfiles(filepath.Join(dir, "none"), []byte(`{"Match": {}}`)); err == nil {
		t.Error("Match in defaults taken")
	}
}

func TestProfileFor(t *testing.T) {
	s := &Server{
		DefaultProfile: Profile{MaxTracks: 1},
		Profiles: []Profile{
			{Name: "UA", Match: ProfileMatch{UserAgent: "SEC_HHP_"}},
			{Name: "UA and model", Match: ProfileMatch{UserAgent: "SEC_HHP_", ModelName: "^UE55H"}},
			{Name: "manufacturer", Match: ProfileMatch{Manufacturer: "(?i)^samsung"}},
		},
		renderers: newRenderers(testLogger()),
	}
	s.Logger = testLogger()
	for i := range s.Profiles {
		if err := s.Profiles[i].compileMatch(); err != nil {
			t.Fatal(err)
		}
	}
	s.renderers.byIP["192.168.1.13"] = map[string]*deviceEntry{
		"http://192.168.1.13:7676/smp_15_": {desc: DeviceDescription{Manufacturer: "Samsung Electronics", ModelName: "UE55H6200"}, fetched: now(), seen: now()},
	}
	req := func(ip, ua string) string {
		r := httptest.NewRequest("POST", "/ctl", nil)
		r.RemoteAddr = ip + ":40000"
		r.Header.Set("User-Agent", ua)
		return s.profileFor(r).Name
	}
	if got := req("192.168.1.13", "SEC_HHP_[TV]Samsung/1.0"); got != "UA and model" {
		t.Errorf("TV: %q", got)
	}
	if got := req("192.168.1.13", "VLC"); got != "manufacturer" {
		t.Errorf("TV, another User-Agent: %q", got)
	}
	if got := req("192.168.1.14", "SEC_HHP_[TV]Samsung/1.0"); got != "UA" {
		t.Errorf("unknown device: %q", got)
	}
	if got := req("192.168.1.14", "VLC"); got != "" {
		t.Errorf("nothing matching: %q", got)
	}
}

func TestSupported(t *testing.T) {
	p := &Profile{Supported: []SupportedFormat{
		{Containers: []string{"mkv", "mp4"}, Video: []VideoFormat{{Codec: "h264"}, {Codec: "hevc"}}, Audio: []string{"aac", "ac3"}},
		{Containers: []string{"ts"}, Video: []VideoFormat{{Codec: "h264"}}, Audio: []string{"ac3"}, MimeType: "video/mpeg"},
	}}
	for _, c := range []struct {
		container, video, audio string
		want                    bool
	}{
		{"matroska,webm", "hevc", "aac", true},
		{"mov,mp4,m4a,3gp,3g2,mj2", "h264", "ac3", true},
		{"mpegts", "hevc", "ac3", false},
		{"mpegts", "h264", "", true},
		{"avi", "h264", "ac3", false},
		{"matroska,webm", "h264", "dts", false},
	} {
		if got := p.supports(c.container, c.video, "", 0, c.audio); got != c.want {
			t.Errorf("%s %s %s: %v", c.container, c.video, c.audio, got)
		}
	}
	if !(&Profile{}).supports("avi", "xvid", "", 0, "mp3") {
		t.Error("no Supported: all")
	}
}
