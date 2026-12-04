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
	"sync"

	"github.com/tailscale/hujson"
	"golang.org/x/text/encoding/htmlindex"
)

// Profile is how a device is served: what it plays, how it seeks, how it
// takes subtitles, which are wanted. Profiles are in the files of a folder
// (supplied, or imported) and in the config (the user's own), all alike:
// settings, and selectors saying which devices they are for: all (none), a
// kind of device (a brand, a series, a model: UserAgent, Manufacturer,
// ModelName, FriendlyName), or one device (UUID or IP). A device is served
// with the settings of those for all, over them those of the kind it is
// (one profile: see Priority), over them its own (see LoadProfiles).
type Profile struct {
	// The names of the profiles it is of (see LoadProfiles), for logs and
	// the URLs of what its device is offered (see Profiles.build).
	Name string `json:"-"`

	// For a kind of device, regular expressions (Go's syntax; "(?i)" for
	// any case): devices whose User-Agent matches UserAgent, or whose UPnP
	// device description matches all of Manufacturer, ModelName and
	// FriendlyName given. dms reads a device's description when the device
	// announces itself on the network (or answers dms's search), so a
	// device may be known by its User-Agent first, then by its description.
	UserAgent    string `json:",omitempty"`
	Manufacturer string `json:",omitempty"`
	ModelName    string `json:",omitempty"`
	FriendlyName string `json:",omitempty"`
	// Of the profiles of a kind matching a device, the one of the highest
	// priority applies (of those, the config's first, then by file name):
	// a model's profile over its brand's, say.
	Priority int `json:",omitempty"`
	// For one device: its UUID (the UDN of its device description,
	// "uuid:..."), or its IP address; one of them, and no other selector.
	UUID string `json:",omitempty"`
	IP   string `json:",omitempty"`

	// The most tracks in one Matroska file; files with more are served with
	// fewer subtitle tracks (see package tracklimit). 0 for no limit.
	MaxTracks int `json:",omitempty"`
	// Subtitle files without markup (<i>, <font ...>, {\an8}): for
	// renderers that show it as text, or show none of it anyway.
	PlainSubtitles bool `json:",omitempty"`
	// The character set subtitle files are sent in (e.g. "windows-1250"),
	// for renderers that don't take UTF-8; UTF-8 when empty.
	DeviceSubtitleCharset string `json:",omitempty"`

	// What it plays, by container; the rest is transcoded when the server
	// transcodes. Empty: everything.
	Supported []SupportedFormat `json:",omitempty"`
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

	// Subtitle languages wanted first (ISO 639-2, e.g. "cze", "eng"): of a
	// video's subtitles, offered first (renderers may show only the
	// first), and kept first when MaxTracks leaves some out.
	PreferredSubtitleLanguages []string `json:",omitempty"`
	// ffmpeg arguments for the video and the audio a renderer doesn't play
	// (DefaultTranscodeVideoArgs, DefaultTranscodeAudioArgs when empty).
	TranscodeVideoArgs []string `json:",omitempty"`
	TranscodeAudioArgs []string `json:",omitempty"`
	// Subtitles burnt into transcodes, always shown then: "none" (the
	// default) or "image": image subtitles (Blu-ray's PGS, DVD's VobSub),
	// which can't be given as subtitle files, in the most wanted language,
	// when no text subtitles are in a language as wanted.
	TranscodeBurnInSubtitles string `json:",omitempty"`

	match []matcher // the selectors of a kind, compiled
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

// matcher is a selector of a kind, compiled.
type matcher struct {
	field string // UserAgent, Manufacturer, ModelName, FriendlyName
	re    *regexp.Regexp
}

func (p *Profile) compileMatch() error {
	p.match = nil
	for _, c := range []struct{ field, expr string }{
		{"UserAgent", p.UserAgent},
		{"Manufacturer", p.Manufacturer},
		{"ModelName", p.ModelName},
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

// matches says whether the profile is for the renderer of the User-Agent
// and the device descriptions (those at its address; one must match all
// the profile's criteria about descriptions).
func (p *Profile) matches(userAgent string, devices []DeviceDescription) bool {
	byDevice := false
	for _, m := range p.match {
		if m.field == "UserAgent" {
			if m.re.MatchString(userAgent) {
				return true
			}
		} else {
			byDevice = true
		}
	}
	if !byDevice {
		return false
	}
	for _, d := range devices {
		if !slices.ContainsFunc(p.match, func(m matcher) bool { return m.field != "UserAgent" && !m.re.MatchString(d.field(m.field)) }) {
			return true
		}
	}
	return false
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

// Profiles are the renderer profiles, as LoadProfiles reads them.
type Profiles struct {
	all, kinds, devices []*profileEntry // see Profile; kinds the config's first
	// For renderers no profile of a kind or of the renderer is for.
	Default *Profile
	// Profiles of renderers by Name.
	built sync.Map
}

// profileEntry is a profile as read.
type profileEntry struct {
	name     string
	settings map[string]any // without the selectors
	p        Profile
}

// selectors are the settings saying which renderers a profile is for.
var selectors = []string{"UserAgent", "Manufacturer", "ModelName", "FriendlyName", "Priority", "UUID", "IP"}

// profileNameSeparator separates the names of the profiles of a Profile in
// its Name.
const profileNameSeparator = " + "

// LoadProfiles reads the profiles in the *.json files of dir (supplied or
// imported; JSON with comments allowed, as the config), one in each, named
// as the file without ".json", in the order of the files' names; and those
// of the config (config, its Profiles: the user's own; a JSON object of
// profiles by name), in their order. A missing dir has no profiles. What is
// wrong is returned as an error, with all that is fine.
func LoadProfiles(dir string, config json.RawMessage) (*Profiles, error) {
	var errs []error
	ps := &Profiles{}
	var kinds []*profileEntry    // the folder's
	names := map[string]string{} // where each is
	add := func(name, where string, o map[string]any, fromConfig bool) {
		err := func() error {
			if name == "" || strings.Contains(name, profileNameSeparator) {
				return fmt.Errorf("profile name %q: empty or with %q", name, profileNameSeparator)
			}
			if prev, ok := names[strings.ToLower(name)]; ok {
				return fmt.Errorf("profile %q: one of the same name in %s", name, prev)
			}
			names[strings.ToLower(name)] = where
			return nil
		}()
		var e *profileEntry
		if err == nil {
			e, err = newProfileEntry(name, o)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
			return
		}
		switch {
		case e.p.UUID != "" || e.p.IP != "":
			ps.devices = append(ps.devices, e)
		case len(e.p.match) > 0:
			if fromConfig {
				ps.kinds = append(ps.kinds, e)
			} else {
				kinds = append(kinds, e)
			}
		default:
			ps.all = append(ps.all, e)
		}
	}

	// the config's first: of the same name as a file's, it is kept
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
		add(kv.key, "config Profiles", o, true)
	}
	configAll := ps.all
	ps.all = nil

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
		add(strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)), file, o, false)
	}
	// without a selector: the config's over the folder's; in one place,
	// none setting what another does
	for _, place := range [][]*profileEntry{ps.all, configAll} {
		set := map[string]string{} // profile by setting
		for _, e := range place {
			for k := range e.settings {
				if prev, ok := set[strings.ToLower(k)]; ok {
					errs = append(errs, fmt.Errorf("profiles %q and %q, both without selectors, both set %s", prev, e.name, k))
				}
				set[strings.ToLower(k)] = e.name
			}
		}
	}
	ps.all = append(ps.all, configAll...)
	// of one device, one profile
	devices := map[string]string{}
	for _, e := range ps.devices {
		key := "UUID " + e.p.UUID
		if e.p.IP != "" {
			key = "IP " + e.p.IP
		}
		if prev, ok := devices[key]; ok {
			errs = append(errs, fmt.Errorf("profiles %q and %q both for %s", prev, e.name, key))
		}
		devices[key] = e.name
	}
	ps.kinds = append(ps.kinds, kinds...)
	ps.Default = ps.build(nil, nil)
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
		return nil, errors.New("both UUID and IP: one device by one of them")
	case one && (len(e.p.match) > 0 || e.p.Priority != 0):
		return nil, errors.New("UUID or IP with selectors of a kind: a profile is for one device or for a kind")
	case e.p.Priority != 0 && len(e.p.match) == 0:
		return nil, errors.New("Priority without UserAgent, Manufacturer, ModelName or FriendlyName: it orders profiles of a kind")
	case e.p.IP != "" && net.ParseIP(e.p.IP) == nil:
		return nil, fmt.Errorf("IP %q: not an IP address", e.p.IP)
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

// build is the Profile of a renderer: the settings of the profiles for all,
// of its kind's (nil for none), of its own (in order, the latter over the
// former).
func (ps *Profiles) build(kind *profileEntry, devices []*profileEntry) *Profile {
	var names []string
	settings := map[string]any{}
	for _, e := range ps.all {
		settings = mergeJSON(settings, e.settings)
	}
	for _, e := range append([]*profileEntry{kind}, devices...) {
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

// byName is the Profile of the Name, nil for none.
func (ps *Profiles) byName(name string) *Profile {
	if name == "" {
		return ps.Default
	}
	if v, ok := ps.built.Load(name); ok {
		return v.(*Profile)
	}
	var kind *profileEntry
	var devices []*profileEntry
	for _, n := range strings.Split(name, profileNameSeparator) {
		find := func(es []*profileEntry) *profileEntry {
			for _, e := range es {
				if e.name == n {
					return e
				}
			}
			return nil
		}
		if e := find(ps.kinds); e != nil && kind == nil && len(devices) == 0 {
			kind = e
		} else if e := find(ps.devices); e != nil {
			devices = append(devices, e)
		} else {
			return nil
		}
	}
	return ps.build(kind, devices)
}

// forRenderer is the Profile of the renderer of the User-Agent, address
// and device descriptions.
func (ps *Profiles) forRenderer(userAgent, ip string, devices []DeviceDescription) *Profile {
	var kind *profileEntry
	for _, e := range ps.kinds {
		if e.p.matches(userAgent, devices) && (kind == nil || e.p.Priority > kind.p.Priority) {
			kind = e
		}
	}
	// by its address, then by its UUID over that
	var own []*profileEntry
	if a := net.ParseIP(ip); a != nil {
		for _, e := range ps.devices {
			if e.p.IP == a.String() {
				own = append(own, e)
			}
		}
	}
	for _, e := range ps.devices {
		if e.p.UUID != "" && slices.ContainsFunc(devices, func(d DeviceDescription) bool {
			return normalizeUUID(d.UDN) == e.p.UUID
		}) {
			own = append(own, e)
		}
	}
	return ps.build(kind, own)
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

// profileFor is the Profile of the renderer making the request (see
// Profile).
func (s *Server) profileFor(r *http.Request) *Profile {
	ps := s.profiles()
	client, _, _ := net.SplitHostPort(r.RemoteAddr)
	var devices []DeviceDescription
	if s.renderers != nil {
		devices = s.renderers.devices(client)
	}
	p := ps.forRenderer(r.UserAgent(), client, devices)
	if prev, ok := s.clientProfiles.Swap(client, p.Name); !ok || prev != p.Name {
		var names []string // all that apply
		for _, e := range ps.all {
			names = append(names, e.name)
		}
		if p.Name != "" {
			names = append(names, p.Name)
		}
		attrs := []any{"client", client, "user_agent", r.UserAgent(), "profiles", strings.Join(names, profileNameSeparator)}
		var models []string // a device may have several descriptions
		for _, d := range devices {
			if d.ModelName != "" && !slices.Contains(models, d.ModelName) {
				models = append(models, d.ModelName)
			}
		}
		if len(models) > 0 {
			attrs = append(attrs, "model_name", strings.Join(models, ", "))
		}
		s.Logger.Info("profiles", attrs...)
	}
	return p
}

var noProfiles = func() *Profiles {
	ps := &Profiles{}
	ps.Default = ps.build(nil, nil)
	return ps
}()

func (s *Server) profiles() *Profiles {
	if s.Profiles == nil {
		return noProfiles
	}
	return s.Profiles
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

// profileByName is the Profile named in a URL (see profileFor), the one
// for all (without selectors) for none or one unknown.
func (s *Server) profileByName(name string) *Profile {
	ps := s.profiles()
	if p := ps.byName(name); p != nil {
		return p
	}
	return ps.Default
}
