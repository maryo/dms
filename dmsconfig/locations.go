package dmsconfig

import (
	"os"
	"os/user"
	"path/filepath"
)

// Locations are where dms keeps its data by a config: by default all in
// DataPath, each one settable apart.
type Locations struct {
	Data      string // DataPath; default .dms in the user's home folder
	Cache     string // CachePath; default cache in Data
	FFprobe   string // FFprobeCachePath; default ffprobe.json in Cache
	Bookmarks string // BookmarksPath; default bookmarks.json in Data
	Devices   string // the devices dms saw: devices.json in Data
	// TranscodeLogPattern; default log/[tsname] in Data (as dms always had
	// it, in ~/.dms)
	TranscodeLogPattern string
	// ProfilesPath; default profiles beside the config file, else beside
	// dms (as releases have them)
	Profiles string
}

// Locate is where dms keeps its data by the config of the file at
// configPath ("" without one: relative paths are then the working
// folder's).
func (c *Config) Locate(configPath string) (l Locations) {
	dir := ""
	if configPath != "" {
		dir = filepath.Dir(configPath)
	}
	at := func(p string) string {
		if p == "" || filepath.IsAbs(p) || dir == "" {
			return p
		}
		return filepath.Join(dir, p)
	}
	in := func(set, base, name string) string {
		if set != "" {
			return at(set)
		}
		if base == "" {
			return ""
		}
		return filepath.Join(base, name)
	}
	l.Data = at(c.DataPath)
	if l.Data == "" {
		if u, err := user.Current(); err == nil {
			l.Data = filepath.Join(u.HomeDir, ".dms")
		}
	}
	l.Cache = in(c.CachePath, l.Data, "cache")
	l.FFprobe = in(c.FFprobeCachePath, l.Cache, "ffprobe.json")
	l.Bookmarks = in(c.BookmarksPath, l.Data, "bookmarks.json")
	l.Devices = in("", l.Data, "devices.json")
	l.TranscodeLogPattern = c.TranscodeLogPattern // a pattern: as given
	if l.TranscodeLogPattern == "" && l.Data != "" {
		l.TranscodeLogPattern = filepath.Join(l.Data, "log", "[tsname]")
	}
	l.Profiles = c.ProfilesPath
	if l.Profiles == "" {
		l.Profiles = "profiles"
	}
	if !filepath.IsAbs(l.Profiles) {
		if dir != "" {
			l.Profiles = filepath.Join(dir, l.Profiles)
		} else if exe, err := os.Executable(); err == nil {
			l.Profiles = filepath.Join(filepath.Dir(exe), l.Profiles)
		}
	}
	return l
}
