package dmsconfig

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEdit(t *testing.T) {
	dir := t.TempDir()
	data := []byte("// dms config\r\n{\r\n  // the name\r\n  \"FriendlyName\": \"dms test\",\r\n  \"Profiles\": {\r\n    \"All TVs\": {\r\n      \"PreferredSubtitleLanguages\": [\"cze\", \"eng\"]\r\n    }\r\n  }\r\n}\r\n")
	for _, c := range [][2]string{
		{"FriendlyName", `"Domácí"`},
		{"BookmarkMinSeconds", `45`},
		{`Profiles."All TVs".Transcode`, `{"BurnInSubtitles":"all"}`},
		{`Profiles.Kids.Uuid`, `"uuid:1"`},
	} {
		var err error
		if data, err = Set(data, c[0], c[1], dir); err != nil {
			t.Fatalf("%v: %v", c, err)
		}
	}
	want := "// dms config\r\n{\r\n  // the name\r\n  \"FriendlyName\": \"Domácí\",\r\n  \"Profiles\": {\r\n    \"All TVs\": {\r\n      \"PreferredSubtitleLanguages\": [\"cze\", \"eng\"],\r\n      \"Transcode\": {\"BurnInSubtitles\": \"all\"}\r\n    },\r\n    \"Kids\": {\r\n      \"Uuid\": \"uuid:1\"\r\n    }\r\n  },\r\n  \"BookmarkMinSeconds\": 45\r\n}\r\n"
	if string(data) != want {
		t.Errorf("got\n%s\nwant\n%s", data, want)
	}
	if out, err := Get(data, `Profiles."All TVs".PreferredSubtitleLanguages`); err != nil || !strings.Contains(string(out), `"cze"`) {
		t.Errorf("get: %q %v", out, err)
	}
	if out, err := Get(data, ""); err != nil || !strings.Contains(string(out), `"BookmarkMinSeconds": 45`) || strings.Contains(string(out), "//") {
		t.Errorf("get all: %q %v", out, err)
	}
	// wrong settings are refused
	for _, c := range [][2]string{
		{"NoSuchSetting", `1`},
		{"BookmarkMinSeconds", `"many"`},
		{`Profiles.Kids.Transcode`, `{"Format":"avi"}`},
		{"FriendlyName", `not JSON`},
	} {
		if _, err := Set(data, c[0], c[1], dir); err == nil {
			t.Errorf("%v taken", c)
		}
	}
	data, err := Unset(data, "BookmarkMinSeconds", dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "BookmarkMinSeconds") || !strings.HasSuffix(string(data), "  }\r\n}\r\n") {
		t.Errorf("after unset:\n%s", data)
	}
	// a new file
	if data, err := Set(nil, "FriendlyName", `"x"`, dir); err != nil || string(data) != "{\n  \"FriendlyName\": \"x\"\n}\n" {
		t.Errorf("new file: %q %v", data, err)
	}
	path := filepath.Join(dir, "config.json")
	if err := WriteFile(path, data); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, data) {
		t.Error("written otherwise")
	}
}

func TestParseConfigPath(t *testing.T) {
	keys, err := parseConfigPath(`Profiles."All TVs".Transcode`)
	if err != nil || strings.Join(keys, "|") != "Profiles|All TVs|Transcode" {
		t.Errorf("%q %v", keys, err)
	}
	for _, bad := range []string{"", "a..b", `a."b`, "a."} {
		if _, err := parseConfigPath(bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
}

func TestDeviceDefaults(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	os.WriteFile(config, []byte(`{
  "DataPath": "data",
  // the TV's own profile is left out of its defaults
  "Profiles": {
    "All": {"PreferredSubtitleLanguages": ["cze"]},
    "Samsungs": {"Manufacturer": "Samsung", "Transcode": {"BurnInSubtitles": "all"}},
    "The TV": {"Uuid": "uuid:TV", "Transcode": {"Enabled": false}},
  },
}`), 0o644)
	// seen now (long ago, it would be forgotten)
	os.Mkdir(filepath.Join(dir, "data"), 0o755)
	os.WriteFile(filepath.Join(dir, "data", "devices.json"), []byte(strings.Replace(
		`[{"udn": "uuid:TV", "manufacturer": "Samsung Electronics", "address": "1.2.3.4", "seen": "NOW"}]`,
		"NOW", time.Now().Format(time.RFC3339), 1)), 0o644)
	for device, want := range map[string]string{
		"uuid:TV": `{"AvoidedAudioLanguages":[],"BurnInSubtitles":"all","EmbeddedSubtitleLineBreak":"","PlainSubtitles":false,"PreferOriginalAudio":false,"PreferredAudioLanguages":[],"PreferredSubtitleLanguages":["cze"],"Transcode":true}`,
		"5.6.7.8": `{"AvoidedAudioLanguages":[],"BurnInSubtitles":"image","EmbeddedSubtitleLineBreak":"","PlainSubtitles":false,"PreferOriginalAudio":false,"PreferredAudioLanguages":[],"PreferredSubtitleLanguages":["cze"],"Transcode":true}`,
	} {
		d, err := DeviceDefaults(config, device)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(d); string(got) != want {
			t.Errorf("%s: got %s, want %s", device, got, want)
		}
	}
}
