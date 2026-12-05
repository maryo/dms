package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tailscale/hujson"

	"github.com/anacrolix/dms/dlna/dms"
)

func TestConfigWithComments(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{
	// the name shown on renderers
	"FriendlyName": "test", /* inline */
	"NoTranscode": true, // trailing comma next
}
`), 0o644)
	var c dmsConfig
	loadConfig(&c, p)
	if c.FriendlyName != "test" || !c.NoTranscode {
		t.Errorf("%+v", c)
	}
}

// TestExampleConfig: the example config shipped with releases is valid,
// its settings (the defaults) uncommented too.
func TestExampleConfig(t *testing.T) {
	data, err := os.ReadFile("config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	// uncommented: "// " before a setting removed
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimLeft(l, " ")
		if strings.HasPrefix(trimmed, "// \"") || strings.HasPrefix(trimmed, "//   ") || trimmed == "// }," || trimmed == "// }" || trimmed == "// ]," {
			l = strings.Replace(l, "// ", "", 1)
		}
		lines = append(lines, l)
	}
	for name, content := range map[string]string{"as shipped": string(data), "uncommented": strings.Join(lines, "\n")} {
		var c dmsConfig
		strict, err := hujson.Standardize([]byte(content))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		d := json.NewDecoder(bytes.NewReader(strict))
		d.DisallowUnknownFields()
		if err := d.Decode(&c); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := dms.LoadProfiles(t.TempDir(), c.Profiles); err != nil {
			t.Errorf("%s: profiles: %v", name, err)
		}
		if name == "uncommented" && (c.Http != ":1338" || c.BookmarkMinSeconds != 30 || c.ProfilesPath != "profiles") {
			t.Errorf("uncommented, not the defaults: %+v", c)
		}
	}
}
