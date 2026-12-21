package profiles

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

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
	if d := ps.Default; d.Name != "generic + All" || d.PreferredSubtitleLanguages[0] != "cze" || d.MaxTracks != 30 || !d.SeeksByBytes() || d.Transcode.MuxRateMbps != 20 || d.Transcode.VideoArgs[0] != "-c:v" {
		t.Errorf("default %+v", d)
	}
	check := func(got *Profile, name string, maxTracks int, plain bool, lang string) {
		t.Helper()
		if got.Name != name || got.MaxTracks != maxTracks || got.PlainSubtitles != plain || got.PreferredSubtitleLanguages[0] != lang {
			t.Errorf("%+v, want %s", got, name)
		}
	}
	p, _ := ps.ForDevice("SEC_HHP_TV", "10.0.0.1", nil)
	// the config's All over the folder's kind
	check(p, "generic + samsung + All", 30, true, "cze")
	tv := []DeviceDescription{{ModelName: "UE55H6200", UDN: "uuid:abc"}}
	p, _ = ps.ForDevice("SEC_HHP_TV", "10.0.0.5", tv)
	check(p, "generic + samsung + All + Models + Kids", 30, false, "deu") // by UUID over by IP
	p, _ = ps.ForDevice("VLC", "10.0.0.5", nil)
	check(p, "generic + All + Kids again", 7, false, "cze")
	if q := ps.ByNames("generic + samsung + All + Models + Kids"); q == nil || q.PreferredSubtitleLanguages[0] != "deu" {
		t.Errorf("by name: %+v", q)
	}
	ps.built = sync.Map{} // dms started again
	if q := ps.ByNames("generic + samsung + All + Models + Kids"); q == nil || q.PlainSubtitles || q.PreferredSubtitleLanguages[0] != "deu" {
		t.Errorf("by name, built again: %+v", q)
	}
	if !ps.Default.Transcode.IsEnabled() {
		t.Error("transcodes not enabled by default")
	}
	if p, _ := ps.ForDevice("VLC", "10.0.0.8", nil); p.Transcode.IsEnabled() || !p.SeeksByBytes() {
		t.Errorf("Enabled false, the rest kept: %+v", p.Transcode)
	}
	if ps.ByNames("generic + gone") != nil {
		t.Error("an unknown profile found")
	}
	if ps.ByNames("") != ps.Default {
		t.Error("no name: not the default")
	}
	if _, err := LoadProfiles(dir, json.RawMessage(`[{"MaxTracks": 1}]`)); err == nil || !strings.Contains(err.Error(), "config Profiles: not an object") {
		t.Errorf("config Profiles an array: %v", err)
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
		if got := p.Supports(c.container, c.video, "", 0, c.audio); got != c.want {
			t.Errorf("%s %s %s: %v", c.container, c.video, c.audio, got)
		}
	}
	if !(&Profile{}).Supports("avi", "xvid", "", 0, "mp3") {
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
	ps, err := LoadProfiles("../../../profiles", nil)
	if err != nil {
		t.Fatal(err)
	}
	tv := []DeviceDescription{{Manufacturer: "Samsung Electronics", ModelName: "UE55H6200"}}
	if p, _ := ps.ForDevice("SEC_HHP_[TV]Samsung LED55/1.0 DLNADOC/1.50", "192.168.1.13", tv); p.Name != "samsung-ue55h6200" || !p.SeeksByBytes() || p.MaxTracks != 32 {
		t.Errorf("the UE55H6200: %+v", p)
	}
}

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

func TestTranscodeFormat(t *testing.T) {
	for in, bad := range map[string]bool{"": false, "ts": false, "TS-Bytes": false, "mkv": false, "avi": true} {
		if err := (&Profile{Transcode: TranscodeSettings{Format: in}}).validate(); (err != nil) != bad {
			t.Errorf("%q: %v", in, err)
		}
	}
	if !(&Profile{Transcode: TranscodeSettings{Format: "ts-bytes"}}).SeeksByBytes() || (&Profile{}).SeeksByBytes() {
		t.Error("seeksByBytes")
	}
	if mkv := (&Profile{Transcode: TranscodeSettings{Format: "mkv"}}); !mkv.Matroska() || !mkv.SeeksByBytes() {
		t.Error("mkv seeks by bytes (its Cues)")
	}
}
