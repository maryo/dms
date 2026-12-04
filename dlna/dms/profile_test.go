package dms

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
			"UserAgent": "SEC_HHP_",
			"MaxTracks": 32,
			"Supported": [{"Containers": ["*"], "Video": [{"Codec": "h264"}], "Audio": ["ac3"]}],
		}`,
		"everyone.json": `{"PreferredSubtitleLanguages": ["eng"], "MaxTracks": 99}`,
		"broken.json":   `{"UserAgent": "x", "Video": []}`,
		"both.json":     `{"UserAgent": "x", "IP": "1.2.3.4"}`,
		"priority.json": `{"Priority": 3}`,
		"array.json":    `[{"MaxTracks": 1}]`,
		"named.json":    `{"Name": "x"}`,
		"My TVs.json":   `{"MaxTracks": 2}`,
	})
	ps, err := LoadProfiles(dir, json.RawMessage(`{
		"All": {"PreferredSubtitleLanguages": ["cze"]},
		"Kids": {"UUID": "uuid:ABC", "PreferredSubtitleLanguages": ["deu"]},
		"My TVs": {"ModelName": "^UE", "Priority": 5, "PlainSubtitles": true}
	}`))
	for _, want := range []string{
		`broken.json: json: unknown field "Video"`,
		`both.json: UUID or IP with selectors of a kind`,
		`priority.json: Priority without UserAgent`,
		`array.json: an array`,
		`named.json: json: unknown field "Name"`,
		`My TVs.json: profile "My TVs": one of the same name in config Profiles`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %s", err, want)
		}
	}
	// for all: everyone.json, then the config's over it
	if d := ps.Default; d.PreferredSubtitleLanguages[0] != "cze" || d.MaxTracks != 99 || d.Name != "" {
		t.Errorf("for all %+v", d)
	}
	// the config's kinds first
	if len(ps.kinds) != 2 || ps.kinds[0].name != "My TVs" || ps.kinds[1].name != "samsung" {
		t.Fatalf("kinds %+v", ps.kinds)
	}
	samsung := ps.forRenderer("SEC_HHP_TV", "10.0.0.1", nil)
	if samsung.Name != "samsung" || samsung.MaxTracks != 32 || samsung.PreferredSubtitleLanguages[0] != "cze" || samsung.PlainSubtitles {
		t.Errorf("Samsung %+v", samsung)
	}
	tv := []DeviceDescription{{ModelName: "UE55H6200", UDN: "uuid:abc"}}
	own := ps.forRenderer("SEC_HHP_TV", "10.0.0.1", tv)
	if own.Name != "My TVs + Kids" || !own.PlainSubtitles || own.MaxTracks != 99 || own.PreferredSubtitleLanguages[0] != "deu" {
		t.Errorf("the TV's own %+v", own)
	}
	if p := ps.byName(own.Name); p != own {
		t.Errorf("by name: %+v", p)
	}
	ps.built = sync.Map{} // dms started again
	if p := ps.byName(own.Name); p == nil || p.PreferredSubtitleLanguages[0] != "deu" || !p.PlainSubtitles {
		t.Errorf("by name, built again: %+v", p)
	}
	if ps.byName("gone") != nil {
		t.Error("an unknown profile found")
	}
	if _, err := LoadProfiles(dir, json.RawMessage(`[{"MaxTracks": 1}]`)); err == nil || !strings.Contains(err.Error(), "config Profiles: not an object") {
		t.Errorf("config Profiles an array: %v", err)
	}
}

func TestProfileFor(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"samsung.json":   `{"UserAgent": "SEC_HHP_", "Manufacturer": "(?i)^samsung"}`,
		"samsung-h.json": `{"Priority": 10, "ModelName": "^UE\\d\\dH\\d{4}$"}`,
		"ue55h.json":     `{"Priority": 10, "ModelName": "^UE55H"}`,
	})
	ps, err := LoadProfiles(dir, json.RawMessage(`{
		"Bedroom": {"UUID": "uuid:0AF0", "PreferredSubtitleLanguages": ["a"]},
		"Kids": {"IP": "10.0.0.9", "PreferredSubtitleLanguages": ["b"]}
	}`))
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
	for _, ip := range []string{"192.168.1.14", "10.0.0.9"} {
		s.renderers.searched[ip] = now() // no searching
	}
	req := func(ip, ua string) *Profile {
		r := httptest.NewRequest("POST", "/ctl", nil)
		r.RemoteAddr = ip + ":40000"
		r.Header.Set("User-Agent", ua)
		return s.profileFor(r)
	}
	for _, c := range []struct{ ip, ua, want string }{
		{"192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", "samsung-h"}, // the model's, first by file name of the highest priority
		{"192.168.1.13", "VLC", "samsung-h"},                           // by the description alone
		{"192.168.1.14", "SEC_HHP_[TV]Samsung LED55/1.0", "samsung"},   // description unknown: by the User-Agent
		{"192.168.1.14", "VLC", ""},
		{"192.168.1.15", "VLC", "samsung + Bedroom"}, // its own, by its UUID
		{"10.0.0.9", "VLC", "Kids"},                  // its own, by its address
	} {
		if got := req(c.ip, c.ua).Name; got != c.want {
			t.Errorf("%s %s: %q, want %q", c.ip, c.ua, got, c.want)
		}
	}
	if p := s.profileByName("samsung + Bedroom"); p.PreferredSubtitleLanguages[0] != "a" {
		t.Errorf("by name: %+v", p)
	}
	if p := s.profileByName("gone"); p != ps.Default {
		t.Errorf("unknown: %+v", p)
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

func TestProfilesConflicts(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"a.json": `{"MaxTracks": 1}`,
		"b.json": `{"MaxTracks": 2}`,
		"c.json": `{"PlainSubtitles": true}`,
	})
	ps, err := LoadProfiles(dir, json.RawMessage(`{
		"Mine": {"MaxTracks": 3},
		"TV": {"UUID": "uuid:X", "MaxTracks": 4},
		"TV again": {"UUID": "x", "MaxTracks": 5},
		"Both": {"UUID": "y", "IP": "1.2.3.4"},
		"Bad IP": {"IP": "tv.local"}
	}`))
	for _, want := range []string{
		`profiles "a" and "b", both without selectors, both set MaxTracks`,
		`profiles "TV" and "TV again" both for UUID x`,
		`both UUID and IP`,
		`IP "tv.local": not an IP address`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %s", err, want)
		}
	}
	if strings.Contains(err.Error(), `"Mine"`) {
		t.Errorf("the config's over the folder's taken for a conflict: %v", err)
	}
	if d := ps.Default; d.MaxTracks != 3 || !d.PlainSubtitles {
		t.Errorf("for all: %+v", d)
	}
}
