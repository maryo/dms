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
			"PlainSubtitles": true,
			"Supported": [{"Video": [{"Codec": "h264"}], "Audio": ["ac3"]}],
		}`,
		"generic.json":  `{"PreferredSubtitleLanguages": ["eng"], "MaxTracks": 99, "Transcode": {"Format": "ts-bytes", "MuxRateMbps": 20}}`,
		"generic2.json": `{"MaxTracks": 1}`,
		"broken.json":   `{"UserAgent": "x", "Video": []}`,
		"both.json":     `{"UserAgent": "x", "Ip": "1.2.3.4"}`,
		"priority.json": `{"Priority": 3, "Uuid": "a"}`,
		"array.json":    `[{"MaxTracks": 1}]`,
		"named.json":    `{"Name": "x"}`,
		"My TVs.json":   `{"MaxTracks": 2, "UserAgent": "y"}`,
	})
	ps, err := LoadProfiles(dir, json.RawMessage(`{
		"All": {"PreferredSubtitleLanguages": ["cze"], "MaxTracks": 30, "Transcode": {"VideoArgs": ["-c:v", "x"]}},
		"Kids": {"Uuid": "uuid:ABC", "PreferredSubtitleLanguages": ["deu"]},
		"Kids again": {"Ip": "10.0.0.5", "MaxTracks": 7},
		"Kids twice": {"Uuid": "abc"},
		"My TVs": {"UserAgent": "z"},
		"Models": {"ModelName": "^UE", "PlainSubtitles": false},
		"Mine too": {"Transcode": {"Format": "ts"}},
		"No transcodes": {"Ip": "10.0.0.8", "Transcode": {"Enabled": false}},
		"Old": {"Ip": "10.0.0.6", "TranscodeSeek": "bytes"},
		"Star": {"Ip": "10.0.0.7", "Supported": [{"Containers": ["*"]}]},
		"Both": {"Uuid": "y", "Ip": "1.2.3.4"},
		"Bad IP": {"Ip": "tv.local"}
	}`))
	for _, want := range []string{
		`generic2.json: profile "generic2": "generic" has no selectors either`,
		`broken.json: json: unknown field "Video"`,
		`both.json: Uuid or Ip with other selectors`,
		`priority.json: Uuid or Ip with other selectors`,
		`array.json: an array`,
		`named.json: json: unknown field "Name"`,
		`config Profiles: profile "My TVs": one of the same name in`,
		`config Profiles: profile "Mine too": "All" has no selectors either`,
		`config Profiles: profile "Kids twice": "Kids" is for the same device`,
		`both Uuid and Ip`,
		`Ip "tv.local": not an IP address`,
		`config Profiles: profile "Old": json: unknown field "TranscodeSeek"`,
		`Supported[0]: Containers "*": leave Containers out for any`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %s", err, want)
		}
	}
	// without selectors: the folder's, the config's over it
	if d := ps.Default; d.Name != "generic + All" || d.PreferredSubtitleLanguages[0] != "cze" || d.MaxTracks != 30 || !d.seeksByBytes() || d.Transcode.MuxRateMbps != 20 || d.Transcode.VideoArgs[0] != "-c:v" {
		t.Errorf("default %+v", d)
	}
	check := func(got *Profile, name string, maxTracks int, plain bool, lang string) {
		t.Helper()
		if got.Name != name || got.MaxTracks != maxTracks || got.PlainSubtitles != plain || got.PreferredSubtitleLanguages[0] != lang {
			t.Errorf("%+v, want %s", got, name)
		}
	}
	p, _ := ps.forDevice("SEC_HHP_TV", "10.0.0.1", nil)
	// the config's All over the folder's kind
	check(p, "generic + samsung + All", 30, true, "cze")
	tv := []DeviceDescription{{ModelName: "UE55H6200", UDN: "uuid:abc"}}
	p, _ = ps.forDevice("SEC_HHP_TV", "10.0.0.5", tv)
	check(p, "generic + samsung + All + Models + Kids", 30, false, "deu") // by UUID over by IP
	p, _ = ps.forDevice("VLC", "10.0.0.5", nil)
	check(p, "generic + All + Kids again", 7, false, "cze")
	if q := ps.byNames("generic + samsung + All + Models + Kids"); q == nil || q.PreferredSubtitleLanguages[0] != "deu" {
		t.Errorf("by name: %+v", q)
	}
	ps.built = sync.Map{} // dms started again
	if q := ps.byNames("generic + samsung + All + Models + Kids"); q == nil || q.PlainSubtitles || q.PreferredSubtitleLanguages[0] != "deu" {
		t.Errorf("by name, built again: %+v", q)
	}
	if !ps.Default.Transcode.enabled() {
		t.Error("transcodes not enabled by default")
	}
	if p, _ := ps.forDevice("VLC", "10.0.0.8", nil); p.Transcode.enabled() || !p.seeksByBytes() {
		t.Errorf("Enabled false, the rest kept: %+v", p.Transcode)
	}
	if ps.byNames("generic + gone") != nil {
		t.Error("an unknown profile found")
	}
	if ps.byNames("") != ps.Default {
		t.Error("no name: not the default")
	}
	if _, err := LoadProfiles(dir, json.RawMessage(`[{"MaxTracks": 1}]`)); err == nil || !strings.Contains(err.Error(), "config Profiles: not an object") {
		t.Errorf("config Profiles an array: %v", err)
	}
}

func TestProfileFor(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"samsung.json":   `{"UserAgent": "SEC_HHP_", "Manufacturer": "(?i)^samsung", "MaxTracks": 1}`,
		"samsung-h.json": `{"ModelName": "^UE\\d\\dH\\d{4}$", "MaxTracks": 2}`,
		"ue55h.json":     `{"ModelName": "^UE55H", "MaxTracks": 3}`,
		"ue40f.json":     `{"ModelName": "^UE40F", "Priority": 1, "MaxTracks": 4}`,
		"f-series.json":  `{"ModelName": "^UE\\d\\dF", "MaxTracks": 5}`,
	})
	ps, err := LoadProfiles(dir, json.RawMessage(`{
		"Bedroom": {"Uuid": "uuid:0AF0", "PreferredSubtitleLanguages": ["a"]},
		"Kids": {"Ip": "10.0.0.9", "PreferredSubtitleLanguages": ["b"]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	s := &Server{Profiles: ps, renderers: newRenderers(testLogger()), Logger: slog.New(slog.NewTextHandler(&logged, nil))}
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
		{"192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", "samsung-h"}, // by model over by User-Agent; samsung-h, ue55h alike: the first
		{"192.168.1.13", "VLC", "samsung-h"},                           // by the description alone
		{"192.168.1.14", "SEC_HHP_[TV]Samsung LED55/1.0", "samsung"},   // description unknown: by the User-Agent
		{"192.168.1.14", "VLC", ""},
		{"192.168.1.15", "VLC", "ue40f + Bedroom"}, // of a higher Priority; its own by its UUID over it
		{"10.0.0.9", "VLC", "Kids"},                // its own, by its address
	} {
		if got := req(c.ip, c.ua).Name; got != c.want {
			t.Errorf("%s %s: %q, want %q", c.ip, c.ua, got, c.want)
		}
	}
	if !strings.Contains(logged.String(), `profiles="samsung-h, ue55h"`) {
		t.Errorf("the tie not logged:\n%s", logged.String())
	}
	if strings.Contains(logged.String(), "f-series") {
		t.Errorf("a tie logged where Priority decided:\n%s", logged.String())
	}
	if p := s.profileByName("ue40f + Bedroom"); p.PreferredSubtitleLanguages[0] != "a" || p.MaxTracks != 4 {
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

func TestSpecificity(t *testing.T) {
	tv := []DeviceDescription{{Manufacturer: "Samsung Electronics", ModelName: "UE55H6200", ModelNumber: "AllShare1.0"}}
	for _, c := range []struct {
		p    Profile
		want int
	}{
		{Profile{ModelNumber: "^AllShare"}, 3},
		{Profile{Manufacturer: "^Samsung", ModelNumber: "^AllShare"}, 3},
		{Profile{Manufacturer: "^Samsung"}, 2},
		{Profile{Manufacturer: "^Samsung", ModelNumber: "^X"}, 0},
		{Profile{UserAgent: "SEC_HHP_"}, 1},
	} {
		if err := c.p.compileMatch(); err != nil {
			t.Fatal(err)
		}
		if got := c.p.specificity("SEC_HHP_[TV]", tv); got != c.want {
			t.Errorf("%+v: %d, want %d", c.p, got, c.want)
		}
	}
}

// TestSuppliedProfiles loads the profiles supplied with dms.
func TestSuppliedProfiles(t *testing.T) {
	ps, err := LoadProfiles("../../profiles", nil)
	if err != nil {
		t.Fatal(err)
	}
	tv := []DeviceDescription{{Manufacturer: "Samsung Electronics", ModelName: "UE55H6200"}}
	if p, _ := ps.forDevice("SEC_HHP_[TV]Samsung LED55/1.0 DLNADOC/1.50", "192.168.1.13", tv); p.Name != "samsung-ue55h6200" || !p.seeksByBytes() || p.MaxTracks != 32 {
		t.Errorf("the UE55H6200: %+v", p)
	}
}
