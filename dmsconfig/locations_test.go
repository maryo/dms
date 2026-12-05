package dmsconfig

import (
	"os/user"
	"path/filepath"
	"testing"
)

func TestLocate(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	home := filepath.Join(u.HomeDir, ".dms")
	cfg := filepath.Join(string(filepath.Separator)+"etc", "dms", "config.json")
	etc := filepath.Dir(cfg)
	for _, c := range []struct {
		name string
		c    Config
		want Locations
	}{
		{"defaults", Config{}, Locations{Data: home, Cache: filepath.Join(home, "cache"),
			FFprobe: filepath.Join(home, "cache", "ffprobe.json"), Bookmarks: filepath.Join(home, "bookmarks.json"),
			Devices: filepath.Join(home, "devices.json"), TranscodeLogPattern: filepath.Join(home, "log", "[tsname]"),
			Profiles: filepath.Join(etc, "profiles")}},
		{"all in DataPath, relative to the config", Config{DataPath: "data"}, Locations{Data: filepath.Join(etc, "data"),
			Cache: filepath.Join(etc, "data", "cache"), FFprobe: filepath.Join(etc, "data", "cache", "ffprobe.json"),
			Bookmarks: filepath.Join(etc, "data", "bookmarks.json"), Devices: filepath.Join(etc, "data", "devices.json"),
			TranscodeLogPattern: filepath.Join(etc, "data", "log", "[tsname]"), Profiles: filepath.Join(etc, "profiles")}},
		{"one apart", Config{DataPath: "/d", CachePath: "/c"}, Locations{Data: "/d", Cache: "/c",
			FFprobe: filepath.Join("/c", "ffprobe.json"), Bookmarks: filepath.Join("/d", "bookmarks.json"),
			Devices: filepath.Join("/d", "devices.json"), TranscodeLogPattern: filepath.Join("/d", "log", "[tsname]"),
			Profiles: filepath.Join(etc, "profiles")}},
	} {
		if got := c.c.Locate(cfg); got != c.want {
			t.Errorf("%s:\ngot  %+v\nwant %+v", c.name, got, c.want)
		}
	}
}
