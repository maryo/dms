package dms

import (
	"encoding/json"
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

func writeProfiles(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadProfiles(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"samsung.json": `{
			// comments allowed
			"Name": "Samsung",
			"Match": {"UserAgent": "SEC_HHP_"},
			"MaxTracks": 32,
			"Supported": [{"Containers": ["*"], "Video": [{"Codec": "h264"}], "Audio": ["ac3"]}],
		}`,
		"samsung2.json": `{"Name": "Samsung", "Match": {"UserAgent": "x"}}`,
		"more.json": `[{"Name": "Other", "Match": {"UserAgent": "Other"}, "PlainSubtitles": true},
			{"Name": "Broken", "Match": {"UserAgent": "x"}, "Video": []},
			{"Name": "Wanting", "Match": {"UserAgent": "x"}, "PreferredSubtitleLanguages": ["eng"]}]`,
	})
	devices := map[string]json.RawMessage{
		"*":        json.RawMessage(`{"PreferredSubtitleLanguages": ["cze"], "TranscodeBurnInSubtitles": "image"}`),
		"uuid:ABC": json.RawMessage(`{"PreferredSubtitleLanguages": ["eng"]}`),
		"10.0.0.1": json.RawMessage(`{"MaxTracks": 3}`),
		"10.0.0.2": json.RawMessage(`{"Bogus": 1}`),
	}

	ps, err := LoadProfiles(dir, devices)
	for _, want := range []string{
		`"Broken": json: unknown field "Video"`,
		`another in`,
		`"Wanting": PreferredSubtitleLanguages belongs in the config's Devices`,
		`"10.0.0.1": MaxTracks: not a setting of Devices`,
		`"10.0.0.2": Bogus: not a setting of Devices`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %s", err, want)
		}
	}
	if def := ps.Default; len(def.PreferredSubtitleLanguages) != 1 || def.MaxTracks != 0 {
		t.Errorf("default %+v", def)
	}
	// more.json, samsung.json, samsung2.json (the second Samsung: left out)
	if len(ps.List) != 2 || ps.List[0].Name != "Other" || ps.List[1].Name != "Samsung" {
		t.Fatalf("profiles %+v", ps.List)
	}
	if s := ps.List[1]; s.MaxTracks != 32 || s.PreferredSubtitleLanguages[0] != "cze" || !s.burnsInImageSubtitles() || len(s.Supported) != 1 {
		t.Errorf("Samsung %+v", s)
	}
	if o := ps.List[0]; !o.PlainSubtitles || o.MaxTracks != 0 {
		t.Errorf("Other %+v", o)
	}
	d := ps.byName("Samsung|abc")
	if d == nil || d.PreferredSubtitleLanguages[0] != "eng" || d.MaxTracks != 32 || !d.burnsInImageSubtitles() {
		t.Errorf("Samsung for device abc: %+v", d)
	}
	if ps.byName("Samsung|10.0.0.2") != nil {
		t.Error("broken device settings taken")
	}
}

func TestProfileFor(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"a.json": `[
			{"Name": "Samsung", "Match": {"UserAgent": "SEC_HHP_", "Manufacturer": "(?i)^samsung"}},
			{"Name": "Samsung H", "Priority": 10, "Match": {"ModelName": "^UE\\d\\dH\\d{4}$"}},
			{"Name": "Samsung H too", "Priority": 10, "Match": {"ModelName": "^UE55H"}}
		]`,
	})
	ps, err := LoadProfiles(dir, map[string]json.RawMessage{
		"uuid:0AF0": json.RawMessage(`{"PreferredSubtitleLanguages": ["a"]}`),
		"10.0.0.9":  json.RawMessage(`{"PreferredSubtitleLanguages": ["b"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Profiles: ps, renderers: newRenderers(testLogger()), Logger: testLogger()}
	s.renderers.byIP["192.168.1.13"] = map[string]*deviceEntry{
		"http://192.168.1.13:7676/smp_15_": {desc: DeviceDescription{Manufacturer: "Samsung Electronics", ModelName: "UE55H6200"}, fetched: now(), seen: now()},
	}
	s.renderers.byIP["192.168.1.15"] = map[string]*deviceEntry{
		"http://192.168.1.15:7676/smp_15_": {desc: DeviceDescription{Manufacturer: "Samsung Electronics", ModelName: "UE40F6400", UDN: "uuid:0af0"}, fetched: now(), seen: now()},
	}
	req := func(ip, ua string) *Profile {
		r := httptest.NewRequest("POST", "/ctl", nil)
		r.RemoteAddr = ip + ":40000"
		r.Header.Set("User-Agent", ua)
		return s.profileFor(r)
	}
	for _, c := range []struct{ ip, ua, want string }{
		{"192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", "Samsung H"}, // the model's, first of the highest priority
		{"192.168.1.13", "VLC", "Samsung H"},                           // by the description alone
		{"192.168.1.14", "SEC_HHP_[TV]Samsung LED55/1.0", "Samsung"},   // description unknown: by the User-Agent
		{"192.168.1.14", "VLC", ""},
		{"192.168.1.15", "VLC", "Samsung|0af0"}, // a device's settings, by its UUID
		{"10.0.0.9", "VLC", "|10.0.0.9"},        // by its address, over the default
	} {
		if got := req(c.ip, c.ua).Name; got != c.want {
			t.Errorf("%s %s: %q, want %q", c.ip, c.ua, got, c.want)
		}
	}
	if p := s.profileByName("Samsung|0af0"); p.PreferredSubtitleLanguages[0] != "a" {
		t.Errorf("by name: %+v", p)
	}
	if p := s.profileByName("|10.0.0.9"); p.PreferredSubtitleLanguages[0] != "b" {
		t.Errorf("default for 10.0.0.9: %+v", p)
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
