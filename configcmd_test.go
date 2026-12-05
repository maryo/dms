package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	orig := "// dms config\r\n{\r\n  // the name\r\n  \"FriendlyName\": \"dms test\",\r\n  \"Profiles\": {\r\n    \"All TVs\": {\r\n      \"PreferredSubtitleLanguages\": [\"cze\", \"eng\"]\r\n    }\r\n  }\r\n}\r\n"
	os.WriteFile(path, []byte(orig), 0o644)
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := configCommand(append([]string{"-config", path}, args...), &out)
		return out.String(), err
	}
	for _, c := range [][]string{
		{"set", "FriendlyName", `"Domácí"`},
		{"set", "BookmarkMinSeconds", `45`},
		{"set", `Profiles."All TVs".Transcode`, `{"BurnInSubtitles":"all"}`},
		{"set", `Profiles.Kids.Uuid`, `"uuid:1"`},
	} {
		if _, err := run(c...); err != nil {
			t.Fatalf("%v: %v", c, err)
		}
	}
	got, _ := os.ReadFile(path)
	want := "// dms config\r\n{\r\n  // the name\r\n  \"FriendlyName\": \"Domácí\",\r\n  \"Profiles\": {\r\n    \"All TVs\": {\r\n      \"PreferredSubtitleLanguages\": [\"cze\", \"eng\"],\r\n      \"Transcode\": {\"BurnInSubtitles\": \"all\"}\r\n    },\r\n    \"Kids\": {\r\n      \"Uuid\": \"uuid:1\"\r\n    }\r\n  },\r\n  \"BookmarkMinSeconds\": 45\r\n}\r\n"
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if out, err := run("get", `Profiles."All TVs".PreferredSubtitleLanguages`); err != nil || !strings.Contains(out, `"cze"`) {
		t.Errorf("get: %q %v", out, err)
	}
	if out, err := run("get"); err != nil || !strings.Contains(out, `"BookmarkMinSeconds": 45`) || strings.Contains(out, "//") {
		t.Errorf("get all: %q %v", out, err)
	}
	// wrong settings are refused, the file left as it is
	before, _ := os.ReadFile(path)
	for _, c := range [][]string{
		{"set", "NoSuchSetting", `1`},
		{"set", "BookmarkMinSeconds", `"many"`},
		{"set", `Profiles.Kids.Transcode`, `{"Format":"avi"}`},
		{"set", "FriendlyName", `not JSON`},
	} {
		if _, err := run(c...); err == nil {
			t.Errorf("%v taken", c)
		}
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the file changed by a refused setting")
	}
	if _, err := run("unset", "BookmarkMinSeconds"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "BookmarkMinSeconds") || !strings.HasSuffix(string(got), "  }\r\n}\r\n") {
		t.Errorf("after unset:\n%s", got)
	}
	// a new file
	os.Remove(path)
	if _, err := run("set", "FriendlyName", `"x"`); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "{\n  \"FriendlyName\": \"x\"\n}\n" {
		t.Errorf("new file: %q", got)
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

func TestConfigDefaultsOfDevice(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	os.WriteFile(config, []byte(`{
  // the TV's own profile is left out of its defaults
  "Profiles": {
    "All": {"PreferredSubtitleLanguages": ["cze"]},
    "Samsungs": {"Manufacturer": "Samsung", "Transcode": {"BurnInSubtitles": "all"}},
    "The TV": {"Uuid": "uuid:TV", "Transcode": {"Enabled": false}},
  },
}`), 0o644)
	// seen now (long ago, it would be forgotten)
	os.WriteFile(filepath.Join(dir, "devices.json"), []byte(strings.Replace(
		`[{"udn": "uuid:TV", "manufacturer": "Samsung Electronics", "address": "1.2.3.4", "seen": "NOW"}]`,
		"NOW", time.Now().Format(time.RFC3339), 1)), 0o644)
	var out bytes.Buffer
	if err := configCommand([]string{"-config", config, "defaults", "uuid:TV"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"BurnInSubtitles":"all","PreferredSubtitleLanguages":["cze"],"Transcode":true}` {
		t.Errorf("got %s", got)
	}
	out.Reset()
	if err := configCommand([]string{"-config", config, "defaults", "5.6.7.8"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"BurnInSubtitles":"image","PreferredSubtitleLanguages":["cze"],"Transcode":true}` {
		t.Errorf("an unknown device: %s", got)
	}
}
