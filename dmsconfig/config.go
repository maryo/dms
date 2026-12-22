// Package dmsconfig is dms's config file: its settings, where dms keeps
// its data by them, and changing the file as a settings GUI does, keeping
// its comments and layout.
package dmsconfig

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/tailscale/hujson"
)

// Config is the config file's settings.
type Config struct {
	Path            string
	Folders         Folders
	IfName          string
	Http            string
	FriendlyName    string
	DeviceIcon      string
	DeviceIconSizes []string
	LogHeaders      bool
	// debug, info (the default), warn or error.
	LogLevel slog.Level
	// The ffprobe cache file; default ffprobe.json in CachePath.
	FFprobeCachePath    string
	NoTranscode         bool
	ForceTranscodeTo    string
	NoProbe             bool
	StallEventSubscribe bool
	NotifyInterval      time.Duration
	IgnoreHidden        bool
	IgnoreUnreadable    bool
	IgnorePaths         []string
	AllowedIps          string       // Comma-separated IPs/CIDRs for JSON config
	AllowedIpNets       []*net.IPNet `json:"-"` // Parsed IP networks, not directly from JSON
	AllowDynamicStreams bool
	// Where transcode logs go, [tsname] the item's name; default
	// log/[tsname] in DataPath.
	TranscodeLogPattern string
	// The user's own renderer profiles (see dms.Profile) by name, besides
	// those in ProfilesPath.
	Profiles json.RawMessage
	// The folder of supplied or imported profiles (see dms.LoadProfiles),
	// relative to the config file's (without one, to dms'); default
	// "profiles".
	ProfilesPath string
	// The character set subtitle files are read in when they aren't UTF-8,
	// nor UTF-16 (with a byte order mark or without), e.g. "windows-1250":
	// it can't be told reliably which 8-bit one it is.
	SubtitleFallbackCharset string
	// The networks dms serves on (see Serves), as netid tells them
	// (netid.Network.Router): a Wi-Fi with a password by its name, a cable's
	// by its router's MAC address: ["wifi:Home", "aa:bb:cc:dd:ee:ff"]. Not
	// given: all networks; empty: none.
	AllowedNetworks []string
	// The folder dms keeps its data in (see Locations), relative to the
	// config file's. Default: .dms in the user's home folder.
	DataPath string
	// The file keeping where renderers stopped playing videos, relative to
	// the config file's. Default: bookmarks.json in DataPath.
	BookmarksPath string
	// Positions under this many seconds remove a bookmark (stopped right at
	// the start, or played to the end).
	BookmarkMinSeconds int
	// What each renderer played last shown: in its folder the file marked
	// ("03 ▶ The War"), and above, the folders holding it first (not at the
	// top); kept with the bookmarks.
	MarkLastPlayed bool
	// The folder of what is kept once made: ffprobe's results (ffprobe.json,
	// unless FFprobeCachePath is given), thumbnails, embedded subtitles of
	// transcoded videos; relative to the config file's. Default: cache in
	// DataPath.
	CachePath string
}

// Read reads the config file into c, over what c has (the defaults): JSON
// with comments (// and /* */) and trailing commas allowed, as JSONC or
// HuJSON. Settings misspelt, or no longer known, are left out and told in
// unknown.
func Read(path string, c *Config) (unknown, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data, c)
}

// Parse is Read of the file's content.
func Parse(data []byte, c *Config) (unknown, err error) {
	std, err := hujson.Standardize(bytes.Clone(data))
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(std))
	d.DisallowUnknownFields()
	if err = d.Decode(c); err != nil && strings.HasPrefix(err.Error(), "json: unknown field") {
		unknown = err
		err = json.Unmarshal(std, c)
	}
	return unknown, err
}
