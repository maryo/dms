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

func raws(objects ...string) []json.RawMessage {
	var ret []json.RawMessage
	for _, o := range objects {
		ret = append(ret, json.RawMessage(o))
	}
	return ret
}

func TestLoadProfiles(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"samsung.json": `{
			// comments allowed
			"Match": {"UserAgent": "SEC_HHP_"},
			"MaxTracks": 32,
			"Supported": [{"Containers": ["*"], "Video": [{"Codec": "h264"}], "Audio": ["ac3"]}],
		}`,
		"more.json": `[
			{"PreferredSubtitleLanguages": ["eng"], "MaxTracks": 99},
			{"Match": {"UserAgent": "x"}, "Video": []},
			{"Match": {"UserAgent": "x"}, "Device": "1.2.3.4"},
			{"Priority": 3},
			{"Nmae": "misspelt"}
		]`,
	})
	ps, err := LoadProfiles(dir, raws(
		`{"PreferredSubtitleLanguages": ["cze"]}`,
		`{"Device": "uuid:ABC", "PreferredSubtitleLanguages": ["deu"]}`,
		`{"Name": "My TVs", "Match": {"ModelName": "^UE"}, "Priority": 5, "PlainSubtitles": true}`,
	))
	for _, want := range []string{
		`more.json[2]: json: unknown field "Video"`,
		`more.json[3]: both Match and Device`,
		`more.json[4]: Priority without Match`,
		`more.json[5]: json: unknown field "Nmae"`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %s", err, want)
		}
	}
	// for all: more.json[1], then the config's over it
	if d := ps.Default; d.PreferredSubtitleLanguages[0] != "cze" || d.MaxTracks != 99 || d.id != "" {
		t.Errorf("for all %+v", d)
	}
	// the config's kinds first
	if len(ps.kinds) != 2 || ps.kinds[0].id != "config Profiles[3]" || ps.kinds[1].id != "samsung.json" {
		t.Fatalf("kinds %+v", ps.kinds)
	}
	samsung := ps.forRenderer("SEC_HHP_TV", "10.0.0.1", nil)
	if samsung.id != "samsung.json" || samsung.MaxTracks != 32 || samsung.PreferredSubtitleLanguages[0] != "cze" || samsung.PlainSubtitles {
		t.Errorf("Samsung %+v", samsung)
	}
	tv := []DeviceDescription{{ModelName: "UE55H6200", UDN: "uuid:abc"}}
	own := ps.forRenderer("SEC_HHP_TV", "10.0.0.1", tv)
	if own.id != "config Profiles[3] + config Profiles[2]" || !own.PlainSubtitles || own.MaxTracks != 99 || own.PreferredSubtitleLanguages[0] != "deu" {
		t.Errorf("the TV's own %+v", own)
	}
	if own.Name != "My TVs (config Profiles[3]) + config Profiles[2]" {
		t.Errorf("for people: %q", own.Name)
	}
	if p := ps.byID(own.id); p != own {
		t.Errorf("by name: %+v", p)
	}
	ps.built = sync.Map{} // dms started again
	if p := ps.byID(own.id); p == nil || p.PreferredSubtitleLanguages[0] != "deu" || !p.PlainSubtitles {
		t.Errorf("by name, built again: %+v", p)
	}
	if ps.byID("gone.json") != nil {
		t.Error("an unknown profile found")
	}
}

func TestProfileFor(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"a.json": `[
			{"Match": {"UserAgent": "SEC_HHP_", "Manufacturer": "(?i)^samsung"}},
			{"Priority": 10, "Match": {"ModelName": "^UE\\d\\dH\\d{4}$"}},
			{"Priority": 10, "Match": {"ModelName": "^UE55H"}}
		]`,
	})
	ps, err := LoadProfiles(dir, raws(
		`{"Device": "uuid:0AF0", "PreferredSubtitleLanguages": ["a"]}`,
		`{"Device": "10.0.0.9", "PreferredSubtitleLanguages": ["b"]}`,
	))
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
		{"192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", "a.json[2]"}, // the model's, first of the highest priority
		{"192.168.1.13", "VLC", "a.json[2]"},                           // by the description alone
		{"192.168.1.14", "SEC_HHP_[TV]Samsung LED55/1.0", "a.json[1]"}, // description unknown: by the User-Agent
		{"192.168.1.14", "VLC", ""},
		{"192.168.1.15", "VLC", "a.json[1] + config Profiles[1]"}, // its own, by its UUID
		{"10.0.0.9", "VLC", "config Profiles[2]"},                 // its own, by its address
	} {
		if got := req(c.ip, c.ua).id; got != c.want {
			t.Errorf("%s %s: %q, want %q", c.ip, c.ua, got, c.want)
		}
	}
	if p := s.profileByName("a.json[1] + config Profiles[1]"); p.PreferredSubtitleLanguages[0] != "a" {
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
