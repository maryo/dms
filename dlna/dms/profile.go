package dms

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/tailscale/hujson"
	"golang.org/x/text/encoding/htmlindex"
)

// Profile is how a kind of renderer is served: what it plays, what it is
// given instead, how it wants subtitles. Its settings are the server's
// ProfileDefaults overridden by the profile's files (see LoadProfiles); the
// default profile, for renderers no profile matches, is ProfileDefaults
// alone.
type Profile struct {
	// Its name, in the URLs of what its renderers are offered.
	Name string `json:",omitempty"`
	// The renderers it is for.
	Match ProfileMatch `json:",omitzero"`

	// Subtitle languages wanted first (ISO 639-2, e.g. "cze", "eng"): of a
	// video's subtitles, offered first (renderers may show only the
	// first), and kept first when MaxTracks leaves some out.
	PreferredSubtitleLanguages []string `json:",omitempty"`
	// The most tracks in one Matroska file; files with more are served with
	// fewer subtitle tracks (see package tracklimit). 0 for no limit.
	MaxTracks int `json:",omitempty"`
	// Subtitle files without markup (<i>, <font ...>, {\an8}): for
	// renderers that show it as text, or show none of it anyway.
	PlainSubtitles bool `json:",omitempty"`
	// The character set subtitle files are sent in (e.g. "windows-1250"),
	// for renderers that don't take UTF-8; UTF-8 when empty.
	DeviceSubtitleCharset string `json:",omitempty"`

	// What it plays, by container; the rest is transcoded when Transcode is
	// on. Empty: everything.
	Supported []SupportedFormat `json:",omitempty"`
	// Whether to transcode what it doesn't play (see Supported).
	Transcode bool `json:",omitempty"`
	// ffmpeg arguments for the video and the audio it doesn't play
	// (DefaultTranscodeVideoArgs, DefaultTranscodeAudioArgs when empty).
	TranscodeVideoArgs []string `json:",omitempty"`
	TranscodeAudioArgs []string `json:",omitempty"`
	// Subtitles burnt into its transcodes, always shown then: "none" (the
	// default) or "image": image subtitles (Blu-ray's PGS, DVD's VobSub),
	// which can't be given as subtitle files, in the most wanted language,
	// when no text subtitles are in a language as wanted.
	TranscodeBurnInSubtitles string `json:",omitempty"`
	// How its transcodes seek: "time" (the default: DLNA time seeks,
	// TimeSeekRange) or "bytes", for renderers that seek only by bytes:
	// MPEG-TS at a constant rate, so that its size and the time at each
	// byte are exact (the padding is sent too).
	TranscodeSeek string `json:",omitempty"`
	// The constant rate of byte-seeking transcodes, Mb/s: fixed, or else
	// so that the video, capped at the source's bitrate times the factor,
	// gets three quarters of it, within the minimum and the maximum (the
	// Default... values when 0).
	TranscodeMuxRateMbps     float64 `json:",omitempty"`
	TranscodeVideoRateFactor float64 `json:",omitempty"`
	TranscodeMuxRateMinMbps  float64 `json:",omitempty"`
	TranscodeMuxRateMaxMbps  float64 `json:",omitempty"`

	match []matcher // Match, compiled
}

// ProfileMatch says which renderers a profile is for: regular expressions
// (Go's syntax; "(?i)" for any case), all of those given matching. The
// renderer's User-Agent is that of its requests; the others are from its
// UPnP device description, which dms reads when the renderer announces
// itself on the network (or answers dms's search). Of the profiles
// matching a renderer, the one matching the most of these applies, of
// those the first.
type ProfileMatch struct {
	UserAgent    string `json:",omitempty"`
	Manufacturer string `json:",omitempty"`
	ModelName    string `json:",omitempty"`
	FriendlyName string `json:",omitempty"`
}

// SupportedFormat is files a renderer plays: in one of the containers,
// with video and audio it plays.
type SupportedFormat struct {
	// Containers by ffprobe's names ("matroska", "mp4", "mpegts", "avi",
	// "asf", "mpeg") or by their usual extensions ("mkv", "ts", "wmv");
	// "*" for any.
	Containers []string
	// The video formats (see VideoFormat) and audio codecs (ffprobe's
	// codec_name) it plays in them; empty: any.
	Video []VideoFormat `json:",omitempty"`
	Audio []string      `json:",omitempty"`
	// The MIME type to give it for files in these containers, when not the
	// usual one: an older Samsung TV won't play MPEG-TS as video/mp2t,
	// which isn't among the types it takes, but does as video/mpeg.
	MimeType string `json:",omitempty"`
}

// containerAliases are the names of ffprobe's container formats by their
// files' usual extensions.
var containerAliases = map[string]string{
	"mkv": "matroska", "mk3d": "matroska", "mka": "matroska",
	"ts": "mpegts", "m2ts": "mpegts", "mts": "mpegts", "tp": "mpegts",
	"m4v": "mp4", "mov": "mp4",
	"wmv": "asf", "wma": "asf",
	"mpg": "mpeg", "vob": "mpeg",
}

// inContainers says whether a file of the container (ffprobe's
// format_name, as "mov,mp4,m4a,3gp,3g2,mj2") is in one of the format's.
func (f SupportedFormat) inContainers(formatName string) bool {
	names := strings.Split(strings.ToLower(formatName), ",")
	for _, c := range f.Containers {
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "*" {
			return true
		}
		if a, ok := containerAliases[c]; ok {
			c = a
		}
		if slices.Contains(names, c) {
			return true
		}
	}
	return false
}

func (f SupportedFormat) playsVideo(codec, profile string, level int) bool {
	return len(f.Video) == 0 || slices.ContainsFunc(f.Video, func(v VideoFormat) bool { return v.plays(codec, profile, level) })
}

func (f SupportedFormat) playsAudio(codec string) bool {
	return len(f.Audio) == 0 || slices.ContainsFunc(f.Audio, func(c string) bool { return strings.EqualFold(c, codec) })
}

// supports says whether the profile's renderer plays the video and audio
// in the container ("" for no stream of the kind); everything when the
// profile says nothing.
func (p *Profile) supports(container, videoCodec, videoProfile string, videoLevel int, audioCodec string) bool {
	if p == nil || len(p.Supported) == 0 {
		return true
	}
	for _, f := range p.Supported {
		if f.inContainers(container) &&
			(videoCodec == "" || f.playsVideo(videoCodec, videoProfile, videoLevel)) &&
			(audioCodec == "" || f.playsAudio(audioCodec)) {
			return true
		}
	}
	return false
}

// matcher is a ProfileMatch criterion, compiled.
type matcher struct {
	field string // UserAgent, Manufacturer, ModelName, FriendlyName
	re    *regexp.Regexp
}

func (p *Profile) compileMatch() error {
	p.match = nil
	for _, c := range []struct{ field, expr string }{
		{"UserAgent", p.Match.UserAgent},
		{"Manufacturer", p.Match.Manufacturer},
		{"ModelName", p.Match.ModelName},
		{"FriendlyName", p.Match.FriendlyName},
	} {
		if c.expr == "" {
			continue
		}
		re, err := regexp.Compile(c.expr)
		if err != nil {
			return fmt.Errorf("Match.%s: %w", c.field, err)
		}
		p.match = append(p.match, matcher{c.field, re})
	}
	return nil
}

// matches is how many criteria of the profile the renderer meets, 0 when
// it doesn't meet them all: by its User-Agent and its device descriptions
// (one of them meeting all those about the description).
func (p *Profile) matches(userAgent string, devices []DeviceDescription) int {
	if len(p.match) == 0 {
		return 0
	}
	byDevice := false
	for _, m := range p.match {
		if m.field == "UserAgent" {
			if !m.re.MatchString(userAgent) {
				return 0
			}
		} else {
			byDevice = true
		}
	}
	if !byDevice {
		return len(p.match)
	}
	for _, d := range devices {
		if !slices.ContainsFunc(p.match, func(m matcher) bool { return m.field != "UserAgent" && !m.re.MatchString(d.field(m.field)) }) {
			return len(p.match)
		}
	}
	return 0
}

func (p *Profile) validate() error {
	var errs []error
	switch strings.ToLower(p.TranscodeSeek) {
	case "", "time", "bytes":
	default:
		errs = append(errs, fmt.Errorf("TranscodeSeek %q: not \"time\" or \"bytes\"", p.TranscodeSeek))
	}
	switch strings.ToLower(p.TranscodeBurnInSubtitles) {
	case "", "none", "image":
	default:
		errs = append(errs, fmt.Errorf("TranscodeBurnInSubtitles %q: not \"none\" or \"image\"", p.TranscodeBurnInSubtitles))
	}
	if p.DeviceSubtitleCharset != "" {
		if _, err := htmlindex.Get(p.DeviceSubtitleCharset); err != nil {
			errs = append(errs, fmt.Errorf("DeviceSubtitleCharset %q: %w", p.DeviceSubtitleCharset, err))
		}
	}
	for i, f := range p.Supported {
		if len(f.Containers) == 0 {
			errs = append(errs, fmt.Errorf("Supported[%d]: no Containers (\"*\" for any)", i))
		}
	}
	return errors.Join(errs...)
}

// LoadProfiles reads the profiles in the *.json files of dir (JSON with
// comments allowed, as the config), in the order of their names: each file
// holds a profile or an array of them. Settings a profile hasn't are
// defaults' (a JSON object of profile settings, ProfileDefaults in the
// config; may be empty). Profiles of the same Name, in one file or
// several, are one: the later's settings override the earlier's (objects
// are merged, the rest replaced), so that a file such as
// "samsung.local.json" can change some of "samsung.json". The default
// profile is defaults alone. A missing dir has no profiles. What is wrong
// is returned as an error, with all the profiles that are fine.
func LoadProfiles(dir string, defaults []byte) (def Profile, profiles []Profile, err error) {
	var errs []error
	defaultsMap := map[string]any{}
	if len(bytes.TrimSpace(defaults)) > 0 {
		if err := json.Unmarshal(defaults, &defaultsMap); err != nil {
			errs = append(errs, fmt.Errorf("ProfileDefaults: %w", err))
			defaultsMap = map[string]any{}
		}
	}
	for k := range defaultsMap {
		if strings.EqualFold(k, "Name") || strings.EqualFold(k, "Match") {
			errs = append(errs, fmt.Errorf("ProfileDefaults: %s belongs in profiles", k))
			delete(defaultsMap, k)
		}
	}
	if err := decodeProfile(defaultsMap, &def); err != nil {
		errs = append(errs, fmt.Errorf("ProfileDefaults: %w", err))
		def = Profile{}
	} else if err := def.validate(); err != nil {
		errs = append(errs, fmt.Errorf("ProfileDefaults: %w", err))
	}

	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		errs = append(errs, err)
	}
	sort.Strings(files)
	var names []string // in the order first seen
	settings := map[string]map[string]any{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err == nil {
			data, err = hujson.Standardize(data)
		}
		var objects []map[string]any
		if err == nil {
			if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '[' {
				err = json.Unmarshal(data, &objects)
			} else {
				var o map[string]any
				err = json.Unmarshal(data, &o)
				objects = append(objects, o)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", file, err))
			continue
		}
		for i, o := range objects {
			name, _ := lookupFold(o, "Name").(string)
			if name == "" {
				errs = append(errs, fmt.Errorf("%s: profile %d has no Name", file, i+1))
				continue
			}
			if prev, ok := settings[name]; ok {
				settings[name] = mergeJSON(prev, o)
			} else {
				names = append(names, name)
				settings[name] = o
			}
		}
	}
	for _, name := range names {
		var p Profile
		err := decodeProfile(mergeJSON(defaultsMap, settings[name]), &p)
		if err == nil {
			err = p.compileMatch()
		}
		if err == nil && len(p.match) == 0 {
			err = errors.New("no Match: it is for no renderer")
		}
		if err == nil {
			err = p.validate()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("profile %q: %w", name, err))
			continue
		}
		profiles = append(profiles, p)
	}
	return def, profiles, errors.Join(errs...)
}

// decodeProfile decodes the settings, none unknown.
func decodeProfile(settings map[string]any, p *Profile) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(p)
}

// mergeJSON is over over base: objects merged (keys matched in any case,
// as encoding/json matches fields), anything else replaced.
func mergeJSON(base, over map[string]any) map[string]any {
	ret := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		ret[k] = v
	}
	for k, v := range over {
		key := k
		for bk := range ret {
			if strings.EqualFold(bk, k) {
				key = bk
				break
			}
		}
		if bo, ok := ret[key].(map[string]any); ok {
			if oo, ok := v.(map[string]any); ok {
				ret[key] = mergeJSON(bo, oo)
				continue
			}
		}
		ret[key] = v
	}
	return ret
}

func lookupFold(m map[string]any, key string) any {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

// profileFor is the profile of the renderer making the request: the
// profile matching it best, else the default profile.
func (s *Server) profileFor(r *http.Request) *Profile {
	var devices []DeviceDescription
	if s.renderers != nil {
		if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			devices = s.renderers.devices(ip)
		}
	}
	best, bestScore := &s.DefaultProfile, 0
	for i := range s.Profiles {
		if score := s.Profiles[i].matches(r.UserAgent(), devices); score > bestScore {
			best, bestScore = &s.Profiles[i], score
		}
	}
	client, _, _ := net.SplitHostPort(r.RemoteAddr)
	if prev, ok := s.clientProfiles.Swap(client, best.Name); !ok || prev != best.Name {
		name := best.Name
		if name == "" {
			name = "(default)"
		}
		attrs := []any{"client", client, "user_agent", r.UserAgent(), "profile", name}
		var models []string // a device may have several descriptions
		for _, d := range devices {
			if d.ModelName != "" && !slices.Contains(models, d.ModelName) {
				models = append(models, d.ModelName)
			}
		}
		if len(models) > 0 {
			attrs = append(attrs, "model_name", strings.Join(models, ", "))
		}
		s.Logger.Info("renderer profile", attrs...)
	}
	return best
}

// mimeTypeFor is the MIME type to give the profile's renderer for the
// audio or video file: as the first of its Supported formats in the file's
// container with a MimeType says, else the usual one.
func (s *Server) mimeTypeFor(p *Profile, path string, t mimeType) string {
	if !(t.IsVideo() || t.IsAudio()) || s.NoProbe ||
		!slices.ContainsFunc(p.Supported, func(f SupportedFormat) bool { return f.MimeType != "" }) {
		return string(t)
	}
	info, err := s.ffmpegProbe(path)
	if err != nil || info == nil {
		return string(t)
	}
	container, _ := info.Format["format_name"].(string)
	for _, f := range p.Supported {
		if f.MimeType != "" && f.inContainers(container) {
			return f.MimeType
		}
	}
	return string(t)
}

// profileByName is the profile named in a URL (see profileFor), the
// default profile for none or one unknown.
func (s *Server) profileByName(name string) *Profile {
	if name != "" {
		for i := range s.Profiles {
			if s.Profiles[i].Name == name {
				return &s.Profiles[i]
			}
		}
	}
	return &s.DefaultProfile
}
