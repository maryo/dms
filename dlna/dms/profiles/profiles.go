// Package profiles are dms's renderer profiles (how a device is served)
// and the file of the devices dms has seen: read by the server and by a
// settings GUI, without the server's code.
package profiles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/hujson"
	"golang.org/x/text/encoding/htmlindex"
)

// Profile is how a device is served: what it plays, how it seeks, how it
// takes subtitles, which are wanted. Profiles are in the files of a folder
// (supplied, or imported) and in the config (the user's own), all alike:
// settings, and selectors saying which devices they are for: all (none), a
// kind of device (a brand, a series, a model: UserAgent, Manufacturer,
// ModelName, ModelNumber, FriendlyName), or one device (Uuid or Ip). How they make up
// the Profile of a device: see LoadProfiles.
type Profile struct {
	// The names of the profiles it is of (see LoadProfiles), for logs and
	// the URLs of what its device is offered (see Profiles.build).
	Name string `json:"-"`

	// For a kind of device, regular expressions (Go's syntax; "(?i)" for
	// any case): devices whose User-Agent matches UserAgent, or whose UPnP
	// device description matches all of Manufacturer, ModelName,
	// ModelNumber and FriendlyName given. dms reads a device's description when the device
	// announces itself on the network (or answers dms's search), so a
	// device may be known by its User-Agent first, then by its description.
	UserAgent    string `json:",omitempty"`
	Manufacturer string `json:",omitempty"`
	ModelName    string `json:",omitempty"`
	ModelNumber  string `json:",omitempty"`
	FriendlyName string `json:",omitempty"`
	// Of the profiles of a kind matching a device, the one of the highest
	// priority applies (of those, the config's first, then by file name):
	// a model's profile over its brand's, say.
	Priority int `json:",omitempty"`
	// For one device: its UUID (the UDN of its device description,
	// "uuid:..."), or its IP address; one of them, and no other selector.
	// Named as the config's other settings (AllowedIps).
	UUID string `json:"Uuid,omitempty"`
	IP   string `json:"Ip,omitempty"`

	// The most tracks in one Matroska file; files with more are served with
	// fewer subtitle tracks (see package mkvpatch). 0 for no limit.
	MaxTracks int `json:",omitempty"`
	// Subtitle files, and text subtitles in Matroska files, without markup
	// (<i>, <font ...>, {\an8}): for renderers that show it as text, or
	// show none of it anyway.
	PlainSubtitles bool `json:",omitempty"`
	// The line break of text subtitles in videos (Matroska files), for
	// renderers that take only that one: "cr" or "lf"; empty to keep them as
	// they are.
	EmbeddedSubtitleLineBreak string `json:",omitempty"`
	// The character set subtitle files are sent in (e.g. "windows-1250"),
	// for renderers that don't take UTF-8: when all of the text fits in
	// it, else UTF-8 (rather than characters lost). UTF-8 when empty.
	PreferredSubtitleCharset string `json:",omitempty"`
	// Subtitle languages wanted first (ISO 639-2, e.g. "cze", "eng"): of a
	// video's subtitles, offered first (renderers may show only the
	// first), and kept first when MaxTracks leaves some out.
	PreferredSubtitleLanguages []string `json:",omitempty"`
	// The audio of Matroska files: the original first (the track flagged
	// so, else named so), then the preferred languages (ISO 639-2), then
	// the others, then the avoided languages (often dubbed); the first is
	// the default. As in the file when none is set.
	PreferOriginalAudio     bool     `json:",omitempty"`
	PreferredAudioLanguages []string `json:",omitempty"`
	AvoidedAudioLanguages   []string `json:",omitempty"`

	// What it plays, by container; the rest is transcoded when the server
	// transcodes. Empty: everything.
	Supported []SupportedFormat `json:",omitempty"`
	// How what it doesn't play is transcoded.
	Transcode TranscodeSettings

	match []matcher // the selectors of a kind, compiled
}

// TranscodeSettings are how a profile's transcodes are made.
type TranscodeSettings struct {
	// What transcodes are made as, and how renderers seek in them: "ts"
	// (the default): MPEG-TS, which DLNA renderers play, seeking by time
	// (DLNA's TimeSeekRange, as Windows Media Player, LG, Sony, newer
	// Samsung TVs do); "ts-bytes": MPEG-TS at a constant rate, so that its
	// size and the time at each byte are exact (the padding is sent too),
	// for renderers that seek only by bytes; "mkv": Matroska with all the
	// video's subtitles and its audio in it (chosen, and subtitles switched
	// off, on the renderer), its index made up front so that renderers
	// seeking by it (Samsung TVs) seek by bytes (see package mkvseek). The
	// video is always transcoded (its key frames every two seconds).
	Format string `json:",omitempty"`
	// false: nothing transcoded for the renderer, though it doesn't play
	// it (as NoTranscode for the server). Default true.
	Enabled *bool `json:",omitempty"`
	// The constant rate of transcodes seeking by bytes, Mb/s: fixed, or else
	// so that the video, capped at the source's bitrate times the factor,
	// gets three quarters of it, within the minimum and the maximum (the
	// Default... values when 0).
	MuxRateMbps     float64 `json:",omitempty"`
	VideoRateFactor float64 `json:",omitempty"`
	MuxRateMinMbps  float64 `json:",omitempty"`
	MuxRateMaxMbps  float64 `json:",omitempty"`
	// ffmpeg arguments for the video and the audio a renderer doesn't play
	// (DefaultTranscodeVideoArgs, DefaultTranscodeAudioArgs when empty).
	VideoArgs []string `json:",omitempty"`
	AudioArgs []string `json:",omitempty"`
	// Subtitles burnt into transcodes, always shown then (only in a language
	// wanted, or untagged): "image" (the default): image subtitles (Blu-ray's
	// PGS, DVD's VobSub), which can't be given as subtitle files, in the most
	// wanted language, when no text subtitles are in a language as wanted;
	// "all": the most wanted subtitles, text or image, for renderers that
	// show no subtitle files; "none". Videos the renderer plays are not
	// transcoded for it.
	BurnInSubtitles string `json:",omitempty"`
	// The height of burnt in text subtitles' letters, in percent of the
	// picture's height (DefaultBurnInTextSize when 0).
	BurnInTextSize float64 `json:",omitempty"`
}

// SupportedFormat is files a renderer plays: in one of the containers,
// with video and audio it plays.
type SupportedFormat struct {
	// Containers by ffprobe's names ("matroska", "mp4", "mpegts", "avi",
	// "asf", "mpeg") or by their usual extensions ("mkv", "ts", "wmv");
	// empty: any.
	Containers []string `json:",omitempty"`
	// The video formats (see VideoFormat) and audio codecs (ffprobe's
	// codec_name) it plays in them; empty: any.
	Video []VideoFormat `json:",omitempty"`
	Audio []string      `json:",omitempty"`
	// The MIME type to give it for files in these containers, when not the
	// usual one (as DLNA gives it: MPEG-TS video/mpeg, say), for renderers
	// that take only some other one.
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
func (f SupportedFormat) InContainers(formatName string) bool {
	if len(f.Containers) == 0 {
		return true
	}
	names := strings.Split(strings.ToLower(formatName), ",")
	for _, c := range f.Containers {
		c = strings.ToLower(strings.TrimSpace(c))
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
func (p *Profile) Supports(container, videoCodec, videoProfile string, videoLevel int, audioCodec string) bool {
	if p == nil || len(p.Supported) == 0 {
		return true
	}
	for _, f := range p.Supported {
		if f.InContainers(container) &&
			(videoCodec == "" || f.playsVideo(videoCodec, videoProfile, videoLevel)) &&
			(audioCodec == "" || f.playsAudio(audioCodec)) {
			return true
		}
	}
	return false
}

// matcher is a selector of a kind, compiled.
type matcher struct {
	field string // UserAgent, Manufacturer, ModelName, ModelNumber, FriendlyName
	re    *regexp.Regexp
}

func (p *Profile) compileMatch() error {
	p.match = nil
	for _, c := range []struct{ field, expr string }{
		{"UserAgent", p.UserAgent},
		{"Manufacturer", p.Manufacturer},
		{"ModelName", p.ModelName},
		{"ModelNumber", p.ModelNumber},
		{"FriendlyName", p.FriendlyName},
	} {
		if c.expr == "" {
			continue
		}
		re, err := regexp.Compile(c.expr)
		if err != nil {
			return fmt.Errorf("%s: %w", c.field, err)
		}
		p.match = append(p.match, matcher{c.field, re})
	}
	return nil
}

// specificity is how specifically the profile of a kind matches the
// device of the User-Agent and the device descriptions (those at its
// address; one must match all the profile's selectors about
// descriptions): 3 by its description with ModelName, ModelNumber or
// FriendlyName (a series, a model), 2 by its description with Manufacturer alone (a
// brand), 1 by its User-Agent, 0 not at all.
func (p *Profile) specificity(userAgent string, devices []DeviceDescription) int {
	byUserAgent, byDescription, byModel := false, false, false
	for _, m := range p.match {
		switch m.field {
		case "UserAgent":
			byUserAgent = m.re.MatchString(userAgent)
		case "Manufacturer":
			byDescription = true
		default:
			byDescription, byModel = true, true
		}
	}
	if byDescription && slices.ContainsFunc(devices, func(d DeviceDescription) bool {
		return !slices.ContainsFunc(p.match, func(m matcher) bool { return m.field != "UserAgent" && !m.re.MatchString(d.field(m.field)) })
	}) {
		if byModel {
			return 3
		}
		return 2
	}
	if byUserAgent {
		return 1
	}
	return 0
}

// LineBreak is EmbeddedSubtitleLineBreak's line break; nil for none.
func (p *Profile) LineBreak() []byte {
	switch strings.ToLower(p.EmbeddedSubtitleLineBreak) {
	case "cr":
		return []byte("\r")
	case "lf":
		return []byte("\n")
	}
	return nil
}

func (p *Profile) validate() error {
	var errs []error
	switch p.TranscodeFormat() {
	case "ts", "ts-bytes", "mkv":
	default:
		errs = append(errs, fmt.Errorf("Transcode Format %q: not \"ts\", \"ts-bytes\" or \"mkv\"", p.Transcode.Format))
	}
	switch strings.ToLower(p.Transcode.BurnInSubtitles) {
	case "", "none", "image", "all":
	default:
		errs = append(errs, fmt.Errorf("Transcode BurnInSubtitles %q: not \"none\", \"image\" or \"all\"", p.Transcode.BurnInSubtitles))
	}
	for i, f := range p.Supported {
		if slices.Contains(f.Containers, "*") {
			errs = append(errs, fmt.Errorf("Supported[%d]: Containers \"*\": leave Containers out for any", i))
		}
	}
	if p.LineBreak() == nil && p.EmbeddedSubtitleLineBreak != "" {
		errs = append(errs, fmt.Errorf("EmbeddedSubtitleLineBreak %q: not \"cr\" or \"lf\"", p.EmbeddedSubtitleLineBreak))
	}
	if p.PreferredSubtitleCharset != "" {
		if _, err := htmlindex.Get(p.PreferredSubtitleCharset); err != nil {
			errs = append(errs, fmt.Errorf("PreferredSubtitleCharset %q: %w", p.PreferredSubtitleCharset, err))
		}
	}
	return errors.Join(errs...)
}

// Profiles are the profiles, as LoadProfiles reads them: of the folder,
// then of the config.
type Profiles struct {
	places [2]profilePlace
	byName map[string]*profileEntry // lower case
	// For devices no profile with selectors is for.
	Default *Profile
	// Profiles of devices by Name.
	built sync.Map
}

// profilePlace is the profiles of one place, the folder or the config.
type profilePlace struct {
	all     *profileEntry   // without selectors
	kinds   []*profileEntry // with selectors of a kind, in order
	devices []*profileEntry // with Uuid or Ip
}

// profileEntry is a profile as read.
type profileEntry struct {
	name     string
	settings map[string]any // without the selectors
	p        Profile
}

// selectors are the settings saying which devices a profile is for.
var selectors = []string{"UserAgent", "Manufacturer", "ModelName", "ModelNumber", "FriendlyName", "Priority", "Uuid", "Ip"}

// profileNameSeparator separates the names of the profiles of a Profile in
// its Name.
const profileNameSeparator = " + "

// LoadProfiles reads the profiles in the *.json files of dir (supplied or
// imported; JSON with comments allowed, as the config), one in each, named
// as the file without ".json", in the order of the files' names; and those
// of the config (config, its Profiles: the user's own; a JSON object of
// profiles by name), in their order. A missing dir has no profiles. What is
// wrong is returned as an error, with all that is fine.
//
// A device gets, of each place, the folder's then the config's, the
// profile without selectors, the profile of its kind, its own profile
// (Uuid or Ip): each over the ones before, setting by setting. Of the
// profiles of its kind matching it, the most specific applies (matching
// its device description by ModelName, ModelNumber or FriendlyName, over
// by Manufacturer alone, over matching its User-Agent), of those the one
// of the highest Priority, of those the first (and that is logged); its
// own by Uuid over its own by Ip.
func LoadProfiles(dir string, config json.RawMessage) (*Profiles, error) {
	var errs []error
	ps := &Profiles{byName: map[string]*profileEntry{}}
	where := map[string]string{} // place of each name, lower case
	add := func(place *profilePlace, name, from string, o map[string]any) {
		err := func() error {
			if name == "" || strings.Contains(name, profileNameSeparator) {
				return fmt.Errorf("profile name %q: empty or with %q", name, profileNameSeparator)
			}
			if prev, ok := where[strings.ToLower(name)]; ok {
				return fmt.Errorf("profile %q: one of the same name in %s", name, prev)
			}
			return nil
		}()
		var e *profileEntry
		if err == nil {
			if e, err = newProfileEntry(name, o); err != nil && from == "config Profiles" {
				err = fmt.Errorf("profile %q: %w", name, err) // a file is known by its name
			}
		}
		if err == nil {
			switch {
			case e.p.UUID != "" || e.p.IP != "":
				for _, d := range place.devices {
					if (e.p.UUID != "" && d.p.UUID == e.p.UUID) || (e.p.IP != "" && d.p.IP == e.p.IP) {
						err = fmt.Errorf("profile %q: %q is for the same device", name, d.name)
					}
				}
				if err == nil {
					place.devices = append(place.devices, e)
				}
			case len(e.p.match) > 0:
				place.kinds = append(place.kinds, e)
			case place.all != nil:
				err = fmt.Errorf("profile %q: %q has no selectors either (one such in a place)", name, place.all.name)
			default:
				place.all = e
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", from, err))
			return
		}
		where[strings.ToLower(name)] = from
		ps.byName[strings.ToLower(name)] = e
	}

	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		errs = append(errs, err)
	}
	sort.Strings(files)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err == nil {
			data, err = hujson.Standardize(data)
		}
		var o map[string]any
		if err == nil {
			if err = json.Unmarshal(data, &o); err != nil && bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) {
				err = errors.New("an array: one profile in a file, named as the file")
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", file, err))
			continue
		}
		add(&ps.places[0], strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)), file, o)
	}
	configProfiles, err := orderedObject(config)
	if err != nil {
		errs = append(errs, fmt.Errorf("config Profiles: %w", err))
	}
	for _, kv := range configProfiles {
		var o map[string]any
		if err := json.Unmarshal(kv.value, &o); err != nil {
			errs = append(errs, fmt.Errorf("config Profiles %q: %w", kv.key, err))
			continue
		}
		add(&ps.places[1], kv.key, "config Profiles", o)
	}
	ps.Default = ps.build([]*profileEntry{ps.places[0].all, ps.places[1].all})
	if err := ps.Default.validate(); err != nil {
		errs = append(errs, fmt.Errorf("profiles without selectors: %w", err))
	}
	return ps, errors.Join(errs...)
}

type keyValue struct {
	key   string
	value json.RawMessage
}

// orderedObject is a JSON object's members in their order; none for null
// or nothing.
func orderedObject(data json.RawMessage) ([]keyValue, error) {
	if len(bytes.TrimSpace(data)) == 0 || string(bytes.TrimSpace(data)) == "null" {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not an object of profiles by name")
	}
	var ret []keyValue
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return ret, err
		}
		var kv keyValue
		kv.key, _ = t.(string)
		if err := d.Decode(&kv.value); err != nil {
			return ret, err
		}
		ret = append(ret, kv)
	}
	return ret, nil
}

func newProfileEntry(name string, o map[string]any) (*profileEntry, error) {
	e := &profileEntry{name: name, settings: map[string]any{}}
	if err := decodeProfile(o, &e.p); err != nil {
		return nil, err
	}
	if err := e.p.compileMatch(); err != nil {
		return nil, err
	}
	if err := e.p.validate(); err != nil {
		return nil, err
	}
	one := e.p.UUID != "" || e.p.IP != ""
	switch {
	case e.p.UUID != "" && e.p.IP != "":
		return nil, errors.New("both Uuid and Ip: one device by one of them")
	case one && (len(e.p.match) > 0 || e.p.Priority != 0):
		return nil, errors.New("Uuid or Ip with other selectors: a profile is for one device or for a kind")
	case e.p.Priority != 0 && len(e.p.match) == 0:
		return nil, errors.New("Priority without UserAgent, Manufacturer, ModelName, ModelNumber or FriendlyName: it orders profiles of a kind")
	case e.p.IP != "" && net.ParseIP(e.p.IP) == nil:
		return nil, fmt.Errorf("Ip %q: not an IP address", e.p.IP)
	}
	e.p.UUID = normalizeUUID(e.p.UUID)
	if ip := net.ParseIP(e.p.IP); ip != nil {
		e.p.IP = ip.String()
	}
	for k, v := range o {
		if !slices.ContainsFunc(selectors, func(s string) bool { return strings.EqualFold(s, k) }) {
			e.settings[k] = v
		}
	}
	return e, nil
}

// build is the Profile of the profiles (nil ones left out), each over the
// ones before.
func (ps *Profiles) build(entries []*profileEntry) *Profile {
	var names []string
	settings := map[string]any{}
	for _, e := range entries {
		if e != nil {
			names = append(names, e.name)
			settings = mergeJSON(settings, e.settings)
		}
	}
	name := strings.Join(names, profileNameSeparator)
	if v, ok := ps.built.Load(name); ok {
		return v.(*Profile)
	}
	p := &Profile{}
	decodeProfile(settings, p) // each checked when loaded
	p.Name = name
	v, _ := ps.built.LoadOrStore(name, p)
	return v.(*Profile)
}

// byNames is the Profile of the Name, nil for one of a profile unknown.
func (ps *Profiles) ByNames(name string) *Profile {
	if name == "" {
		return ps.Default
	}
	if v, ok := ps.built.Load(name); ok {
		return v.(*Profile)
	}
	var entries []*profileEntry
	if name != "" {
		for _, n := range strings.Split(name, profileNameSeparator) {
			e, ok := ps.byName[strings.ToLower(n)]
			if !ok {
				return nil
			}
			entries = append(entries, e)
		}
	}
	return ps.build(entries)
}

// forDevice is the Profile of the device of the User-Agent, address and
// device descriptions; and the profiles of its kind as specific as the one
// chosen, of the same Priority (the first of them chosen).
func (ps *Profiles) ForDevice(userAgent, ip string, devices []DeviceDescription) (p *Profile, ties []string) {
	var entries []*profileEntry
	for _, place := range ps.places {
		entries = append(entries, place.all)
		var kind *profileEntry
		var kindTies []string
		kindSpecificity := 0
		for _, e := range place.kinds {
			s := e.p.specificity(userAgent, devices)
			switch {
			case s == 0:
			case kind == nil || s > kindSpecificity || (s == kindSpecificity && e.p.Priority > kind.p.Priority):
				kind, kindSpecificity, kindTies = e, s, nil
			case s == kindSpecificity && e.p.Priority == kind.p.Priority:
				if len(kindTies) == 0 {
					kindTies = append(kindTies, kind.name)
				}
				kindTies = append(kindTies, e.name)
			}
		}
		ties = append(ties, kindTies...)
		entries = append(entries, kind)
		// its own: by UUID, else by address
		var own *profileEntry
		for _, e := range place.devices {
			if e.p.UUID != "" && slices.ContainsFunc(devices, func(d DeviceDescription) bool { return normalizeUUID(d.UDN) == e.p.UUID }) {
				own = e
			}
		}
		if a := net.ParseIP(ip); own == nil && a != nil {
			for _, e := range place.devices {
				if e.p.IP == a.String() {
					own = e
				}
			}
		}
		entries = append(entries, own)
	}
	return ps.build(entries), ties
}

// normalizeUUID is a UUID as compared: in lower case without "uuid:".
func normalizeUUID(uuid string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(uuid)), "uuid:")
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

// VideoFormat is a kind of video a renderer plays: a codec (ffprobe's
// codec_name, e.g. "h264", "hevc"), optionally only some of its profiles
// (ffprobe's profile, e.g. "Main 10") up to a level (ffprobe's level: for
// HEVC 30 times the level, 93 is 3.1; for H.264 10 times, 41 is 4.1).
type VideoFormat struct {
	Codec    string
	Profiles []string `json:",omitempty"`
	MaxLevel int      `json:",omitempty"`
}

func (f VideoFormat) plays(codec, profile string, level int) bool {
	if !strings.EqualFold(f.Codec, codec) {
		return false
	}
	if len(f.Profiles) > 0 && !slices.ContainsFunc(f.Profiles, func(p string) bool { return strings.EqualFold(p, profile) }) {
		return false
	}
	return f.MaxLevel <= 0 || level <= f.MaxLevel
}

// Default ffmpeg arguments for what a renderer doesn't play: H.264 as good
// as the original looks (the CRF sets the quality, the preset mostly the
// size), and AC3, which keeps 5.1.
var (
	DefaultTranscodeVideoArgs = []string{"-c:v", "libx264", "-preset", "medium", "-crf", "18",
		"-pix_fmt", "yuv420p", "-profile:v", "high", "-level:v", "4.1", "-maxrate", "40M", "-bufsize", "80M"}
	DefaultTranscodeAudioArgs = []string{"-c:a", "ac3", "-b:a", "640k"}
)

// IsEnabled says whether the profile's renderer is given transcodes.
func (t TranscodeSettings) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// TranscodeFormat is the profile's Transcode Format: "ts" (the default),
// "ts-bytes" or "mkv" (others are wrong).
func (p *Profile) TranscodeFormat() string {
	if p.Transcode.Format == "" {
		return "ts"
	}
	return strings.ToLower(p.Transcode.Format)
}

func (p *Profile) TranscodeVideoArgs() []string {
	if len(p.Transcode.VideoArgs) > 0 {
		return p.Transcode.VideoArgs
	}
	return DefaultTranscodeVideoArgs
}

func (p *Profile) TranscodeAudioArgs() []string {
	if len(p.Transcode.AudioArgs) > 0 {
		return p.Transcode.AudioArgs
	}
	return DefaultTranscodeAudioArgs
}

// BurnInMode is the profile's Transcode BurnInSubtitles: "image" (the
// default), "all" or "none".
func (p *Profile) BurnInMode() string {
	if p.Transcode.BurnInSubtitles == "" {
		return "image"
	}
	return strings.ToLower(p.Transcode.BurnInSubtitles)
}

// DefaultBurnInTextSize is the height of burnt in text subtitles' letters,
// in percent of the picture's height: libass's FontSize 22 (its 16 for
// srt looked small on a TV).
const DefaultBurnInTextSize = 22.0 / 288 * 100

// BurnInTextSize is the profile's BurnInTextSize, or the default.
func (p *Profile) BurnInTextSize() float64 {
	if p.Transcode.BurnInTextSize > 0 {
		return p.Transcode.BurnInTextSize
	}
	return DefaultBurnInTextSize
}

// SeeksByBytes says whether the profile's transcodes seek by bytes.
func (p *Profile) SeeksByBytes() bool {
	return p.TranscodeFormat() == "ts-bytes" || p.Matroska()
}

// Matroska says whether the profile's transcodes are Matroska (Format
// "mkv").
func (p *Profile) Matroska() bool {
	return p.TranscodeFormat() == "mkv"
}

// DeviceDescription is what a device's UPnP description says of it.
type DeviceDescription struct {
	Location     string
	UDN          string // its UUID, "uuid:..."
	DeviceType   string
	Manufacturer string
	ModelName    string
	ModelNumber  string
	FriendlyName string
}

func (d DeviceDescription) field(name string) string {
	switch name {
	case "Manufacturer":
		return d.Manufacturer
	case "ModelName":
		return d.ModelName
	case "ModelNumber":
		return d.ModelNumber
	case "FriendlyName":
		return d.FriendlyName
	}
	return ""
}

// KnownDevice is a device in the file.
type KnownDevice struct {
	UDN          string `json:"udn,omitempty"`
	Name         string `json:"name,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Model        string `json:"model,omitempty"`
	ModelNumber  string `json:"modelNumber,omitempty"`
	// Of a client that connected.
	UserAgent string `json:"userAgent,omitempty"`
	Address   string `json:"address"`
	// The profiles applied to it, in their order, when it last browsed.
	Profiles string `json:"profiles,omitempty"`
	// When it was last heard of on the network, or connected.
	Seen time.Time `json:"seen"`
	// When it last browsed or played; zero: never.
	Connected time.Time `json:"connected,omitzero"`
}

// ForgetAfter is how long a device not seen stays in the file.
const ForgetAfter = 90 * 24 * time.Hour

// ReadKnownDevices are the devices in the file, those seen in the last 90
// days; none without a file.
func ReadKnownDevices(path string) ([]KnownDevice, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var devices []KnownDevice
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	ret := devices[:0]
	for _, d := range devices {
		if time.Since(d.Seen) <= ForgetAfter {
			ret = append(ret, d)
		}
	}
	return ret, nil
}

// SortKnownDevices sorts by name, then address.
func SortKnownDevices(devices []KnownDevice) {
	name := func(d KnownDevice) string {
		if d.Name != "" {
			return d.Name
		}
		return d.UserAgent
	}
	slices.SortFunc(devices, func(a, b KnownDevice) int {
		if c := strings.Compare(strings.ToLower(name(a)), strings.ToLower(name(b))); c != 0 {
			return c
		}
		return strings.Compare(a.Address, b.Address)
	})
}

// DeviceSettings are the settings a GUI offers per device.
type DeviceSettings struct {
	Transcode                  bool
	BurnInSubtitles            string
	PreferredSubtitleLanguages []string
	PreferOriginalAudio        bool
	PreferredAudioLanguages    []string
	AvoidedAudioLanguages      []string
	PlainSubtitles             bool
	EmbeddedSubtitleLineBreak  string
}

// DeviceDefaults are what a device gets of the settings a GUI offers
// beside the defaults, from the profiles (those of the device alone, by
// Uuid or Ip, left out of them by the caller).
func (ps *Profiles) DeviceDefaults(userAgent string, d DeviceDescription) DeviceSettings {
	var devices []DeviceDescription
	if d.UDN != "" || d.ModelName != "" || d.Manufacturer != "" {
		devices = append(devices, d)
	}
	p, _ := ps.ForDevice(userAgent, "", devices)
	return DeviceSettings{
		Transcode:                  p.Transcode.IsEnabled(),
		BurnInSubtitles:            p.BurnInMode(),
		PreferredSubtitleLanguages: p.PreferredSubtitleLanguages,
		PreferOriginalAudio:        p.PreferOriginalAudio,
		PreferredAudioLanguages:    p.PreferredAudioLanguages,
		AvoidedAudioLanguages:      p.AvoidedAudioLanguages,
		PlainSubtitles:             p.PlainSubtitles,
		EmbeddedSubtitleLineBreak:  p.EmbeddedSubtitleLineBreak,
	}
}

// None are no profiles: every device served alike.
func None() *Profiles {
	ps := &Profiles{}
	ps.Default = ps.build(nil)
	return ps
}

// ForgetKnownDevice takes the device of the key (its UDN, else its
// address) out of the devices file: dms, running, forgets it too, until it
// sees it again.
func ForgetKnownDevice(path, key string) error {
	devices, err := ReadKnownDevices(path)
	if err != nil {
		return err
	}
	kept := []KnownDevice{}
	for _, d := range devices {
		if d.UDN != key && !(d.UDN == "" && d.Address == key) {
			kept = append(kept, d)
		}
	}
	if len(kept) == len(devices) {
		return nil
	}
	data, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
