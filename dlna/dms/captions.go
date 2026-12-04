package dms

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	stdunicode "unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/unicode/norm"
)

// A caption is a subtitle file next to a video: named as the video, then
// optional tags, then its extension, as Jellyfin and Kodi take them:
// "Film.srt", "Film.cs.srt", "Film.eng.forced.srt".
type caption struct {
	Path     string // in Server.FS; the video's for an embedded one
	Format   string // srt, smi, ass, ssa, vtt
	Language string // canonical ISO 639-2/T, "" when not tagged
	Forced   bool
	SDH      bool
	// An embedded subtitle stream of the video, served as srt (see
	// embeddedcaptions.go), and its index.
	Embedded bool
	Stream   int
}

// captionFormats are the text formats taken; srt and smi go to renderers
// as they are, the others converted to srt by ffmpeg.
var captionFormats = map[string]bool{"srt": true, "smi": true, "ass": true, "ssa": true, "vtt": true}

// captionsFor finds the captions of the video at videoPath, the most
// wanted first: the preferred languages in their order, then untagged
// ones, then the others; within a language full ones before SDH before
// forced (renderers that take one show only the first).
func (s *Server) captionsFor(videoPath string, embedded bool, p *Profile) []caption {
	dir, file := path.Split(videoPath)
	dir = path.Clean(dir)
	base := strings.TrimSuffix(file, path.Ext(file))
	entries, err := fs.ReadDir(s.FS, dir)
	if err != nil {
		return nil
	}
	var ret []caption
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || name == file || !strings.HasPrefix(name, base+".") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(name, base+"."), ".")
		format := strings.ToLower(parts[len(parts)-1])
		if !captionFormats[format] {
			continue
		}
		c := caption{Path: path.Join(dir, name), Format: format}
		for _, tag := range parts[:len(parts)-1] {
			switch t := strings.ToLower(tag); t {
			case "forced", "foreign":
				c.Forced = true
			case "sdh", "cc", "hi":
				c.SDH = true
			case "default":
			default:
				if l, ok := languageTag(t); ok && c.Language == "" {
					c.Language = l
				}
			}
		}
		ret = append(ret, c)
	}
	if embedded {
		ret = append(ret, s.embeddedCaptions(videoPath)...)
	}
	// of those in a language wanted (or untagged), files before embedded
	// ones: put next to the video on purpose; then by language and kind
	sort.SliceStable(ret, func(i, j int) bool {
		if a, b := p.wantsLanguage(ret[i]), p.wantsLanguage(ret[j]); a != b {
			return a
		}
		if a, b := ret[i].Embedded, ret[j].Embedded; a != b && p.wantsLanguage(ret[i]) {
			return b
		}
		if a, b := p.captionRank(ret[i]), p.captionRank(ret[j]); a != b {
			return a < b
		}
		return ret[i].Path < ret[j].Path
	})
	return ret
}

// captionRank orders subtitles, the lower the more wanted: the preferred
// languages in their order, then untagged, then the others; within a
// language full ones before SDH before forced.
func (p *Profile) captionRank(c caption) int {
	lang := len(p.PreferredSubtitleLanguages) + 1
	if c.Language == "" {
		lang = len(p.PreferredSubtitleLanguages)
	}
	for i, l := range p.PreferredSubtitleLanguages {
		if canonicalLanguage(l) == c.Language {
			lang = i
			break
		}
	}
	kind := 0
	switch {
	case c.Forced:
		kind = 2
	case c.SDH:
		kind = 1
	}
	return lang*3 + kind
}

// captionType is the caption's type for Samsung renderers: what they are
// sent (other formats are converted to srt).
func (c caption) captionType() string {
	if c.Format == "smi" {
		return "smi"
	}
	return "srt"
}

// subtitleLink is what a short subtitle URL stands for: the video's n-th
// caption, for the profile (may be empty), which says how the renderer
// wants them.
type subtitleLink struct {
	videoPath string
	n         int
	profile   string
}

// captionURL is where the video's n-th caption is served: a short URL,
// /subtitle/<token>/<name>.<type>, the name the video's file name cut
// short, for people reading logs. An older Samsung TV ignores subtitles at
// longer URLs (about 140 characters and over, path and profile in the
// query, it took no subtitles at all, though it played the videos at
// longer ones). The token stands for the link until dms is restarted;
// renderers browse again after that.
func (s *Server) captionURL(host, videoPath string, n int, profile, captionType string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", videoPath, n, profile)))
	token := hex.EncodeToString(sum[:6])
	s.subtitleLinks.Store(token, subtitleLink{videoPath: videoPath, n: n, profile: profile})
	name := urlName(strings.TrimSuffix(path.Base(videoPath), path.Ext(videoPath)), 40)
	return (&url.URL{Scheme: "http", Host: host, Path: subtitlePath + "/" + token + "/" + name + "." + captionType}).String()
}

// urlName is name as it may be in a URL as it is, at most max characters:
// letters without diacritics, digits, "-", "_" and "."; others become "-".
func urlName(name string, max int) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(name) {
		switch {
		case stdunicode.Is(stdunicode.Mn, r): // diacritics
		case r < 0x80 && (stdunicode.IsLetter(r) || stdunicode.IsDigit(r) || r == '_' || r == '.'):
			b.WriteRune(r)
		case !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-.")
	if len(s) > max {
		s = strings.TrimRight(s[:max], "-.")
	}
	if s == "" {
		s = "subtitles"
	}
	return s
}

// subtitleRequest is the video, caption and profile a subtitle request is
// for: by its token (see captionURL), or by path, n and profile in the
// query, as URLs were before.
func (s *Server) subtitleRequest(r *http.Request) (videoPath string, n int, profile string, ok bool) {
	if name, found := strings.CutPrefix(r.URL.Path, subtitlePath+"/"); found {
		token, _, _ := strings.Cut(name, "/")
		v, ok := s.subtitleLinks.Load(token)
		if !ok {
			return "", 0, "", false
		}
		l := v.(subtitleLink)
		return l.videoPath, l.n, l.profile, true
	}
	q := r.URL.Query()
	n, _ = strconv.Atoi(q.Get("n"))
	return s.filePath(q.Get("path")), n, q.Get("profile"), true
}

// serveSubtitle serves the n-th caption of the video in path (the first
// without n): as UTF-8 (see toUTF8) or the profile's
// PreferredSubtitleCharset, srt for formats renderers don't take, and
// without markup for profiles with PlainSubtitles.
func (me *Server) serveSubtitle(w http.ResponseWriter, r *http.Request) {
	videoPath, n, profileName, ok := me.subtitleRequest(r)
	if !ok {
		http.Error(w, "no such subtitles (dms restarted since they were offered?)", http.StatusNotFound)
		return
	}
	if ignored, err := me.IgnorePath(videoPath); err != nil || ignored {
		http.Error(w, "no such object", http.StatusNotFound)
		return
	}
	p := me.profileByName(profileName)
	captions := me.captionsFor(videoPath, me.wantsEmbeddedCaptions(videoPath, p), p)
	if n < 0 || n >= len(captions) {
		http.Error(w, "no such subtitles", http.StatusNotFound)
		return
	}
	c := captions[n]
	text, err := me.captionText(c)
	if err != nil {
		me.Logger.Info("subtitles", "path", c.Path, "error", err)
		http.Error(w, "subtitles: "+err.Error(), http.StatusInternalServerError)
		return
	}
	charset := "utf-8"
	if p.PlainSubtitles && c.captionType() == "srt" {
		text = plainSRT(text)
	}
	if p.PreferredSubtitleCharset != "" {
		if text, charset, err = fromUTF8(text, p.PreferredSubtitleCharset); err != nil {
			me.Logger.Info("subtitles", "path", c.Path, "error", err)
			http.Error(w, "subtitles: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	contentType := "text/srt"
	if c.captionType() == "smi" {
		contentType = "smi/caption"
	}
	w.Header().Set("Content-Type", contentType+"; charset="+charset)
	w.Header().Set("Content-Length", strconv.Itoa(len(text)))
	if r.Method != http.MethodHead {
		w.Write(text)
	}
}

// captionText is the caption as UTF-8, in the format it is sent in.
func (me *Server) captionText(c caption) ([]byte, error) {
	if c.Embedded {
		return me.embeddedCaptionText(c)
	}
	if c.Format == "srt" || c.Format == "smi" {
		data, err := fs.ReadFile(me.FS, c.Path)
		if err != nil {
			return nil, err
		}
		return me.toUTF8(data)
	}
	// a text format renderers don't take: as srt, by ffmpeg
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
	if data, err := fs.ReadFile(me.FS, c.Path); err == nil {
		if charset := me.subtitleCharset(data); charset != "" {
			args = append(args, "-sub_charenc", charset)
		}
	}
	args = append(args, "-i", me.realFilePath(c.Path), "-f", "srt", "-")
	cmd := exec.Command("ffmpeg", args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("to srt: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	// ffmpeg writes ASS styles as <font> tags, with sizes for the video's
	// pixels; renderers may show them as text. <i> and <b> stay: plain srt
	// files have them too.
	return fontTags.ReplaceAll(out.Bytes(), nil), nil
}

var fontTags = regexp.MustCompile(`(?i)</?font[^>]*>`)

// toUTF8 is data as UTF-8: as it is if it is UTF-8, UTF-16 by its byte
// order mark or by its zero bytes, else read as SubtitleFallbackCharset
// (as it is without one).
func (me *Server) toUTF8(data []byte) ([]byte, error) {
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		return unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(data)
	}
	if order, ok := utf16Order(data); ok {
		return unicode.UTF16(order, unicode.IgnoreBOM).NewDecoder().Bytes(data)
	}
	if utf8.Valid(data) || me.SubtitleFallbackCharset == "" {
		return data, nil
	}
	enc, err := htmlindex.Get(me.SubtitleFallbackCharset)
	if err != nil {
		return nil, fmt.Errorf("SubtitleFallbackCharset %q: %w", me.SubtitleFallbackCharset, err)
	}
	return enc.NewDecoder().Bytes(data)
}

// subtitleCharset is the charset to tell ffmpeg a subtitle file is in, as
// toUTF8 reads it; "" when ffmpeg knows (UTF-8, UTF-16 with a byte order
// mark).
func (me *Server) subtitleCharset(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		return ""
	}
	if order, ok := utf16Order(data); ok {
		if order == unicode.BigEndian {
			return "UTF-16BE"
		}
		return "UTF-16LE"
	}
	if utf8.Valid(data) {
		return ""
	}
	return me.SubtitleFallbackCharset
}

// utf16Order is the byte order of UTF-16 text without a byte order mark,
// known by its zero bytes: the high bytes of most characters of Latin
// scripts, digits, spaces and line breaks are zero, at odd offsets in
// little-endian, at even ones in big-endian. Text in 8-bit charsets and
// UTF-8 has none.
func utf16Order(data []byte) (unicode.Endianness, bool) {
	data = data[:min(len(data), 4096)&^1]
	if len(data) < 16 {
		return unicode.LittleEndian, false
	}
	var even, odd int
	for i := 0; i < len(data); i += 2 {
		if data[i] == 0 {
			even++
		}
		if data[i+1] == 0 {
			odd++
		}
	}
	pairs := len(data) / 2
	switch {
	case odd > pairs/2 && even == 0:
		return unicode.LittleEndian, true
	case even > pairs/2 && odd == 0:
		return unicode.BigEndian, true
	}
	return unicode.LittleEndian, false
}

// fromUTF8 is UTF-8 text in the charset, and the charset's name; as it is,
// UTF-8, when the charset hasn't all of its characters.
func fromUTF8(text []byte, charset string) ([]byte, string, error) {
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return nil, "", fmt.Errorf("PreferredSubtitleCharset %q: %w", charset, err)
	}
	name, _ := htmlindex.Name(enc)
	if name == "utf-8" {
		return text, name, nil
	}
	out, err := enc.NewEncoder().Bytes(bytes.TrimPrefix(text, []byte("\xef\xbb\xbf")))
	if err != nil {
		return text, "utf-8", nil
	}
	return out, name, nil
}

// Markup in srt files: the tags players take (<i>, <font color="...">,
// WebVTT's <c.yellow> and <v Name>), opening or closing, paired or not,
// and ASS override blocks ({\an8}, {\i1}). Other text in angle brackets
// is text: srt has no escapes.
var (
	srtTags     = regexp.MustCompile(`(?i)</?(?:i|b|u|s|font|span|ruby|rt|c|v)(?:[\s.][^<>]*)?>`)
	srtOverride = regexp.MustCompile(`\{\\[^{}]*\}`)
)

// plainSRT is srt without markup, for renderers that show it as text.
func plainSRT(srt []byte) []byte {
	return srtOverride.ReplaceAll(srtTags.ReplaceAll(srt, nil), nil)
}

// setCaptionInfoHeader answers a Samsung renderer's getCaptionInfo.sec
// request header: CaptionInfo.sec with the first caption's URL.
func (me *Server) setCaptionInfoHeader(w http.ResponseWriter, r *http.Request, videoPath string) {
	if r.Header.Get("getCaptionInfo.sec") == "" {
		return
	}
	p := me.profileByName(r.URL.Query().Get("profile"))
	if !me.offersCaptions(videoPath, p) {
		return
	}
	if captions := me.captionsFor(videoPath, me.wantsEmbeddedCaptions(videoPath, p), p); len(captions) > 0 {
		// as MiniDLNA writes it, not canonicalized ("Captioninfo.sec"):
		// renderers may match it case-sensitively
		w.Header()["CaptionInfo.sec"] = []string{me.captionURL(r.Host, videoPath, 0, r.URL.Query().Get("profile"), captions[0].captionType())}
	}
}

// languageTag is the canonical language of a file name tag: an ISO 639
// code or an English name of a language; ok is false for other tags.
func languageTag(tag string) (lang string, ok bool) {
	if l, ok := languageNames[tag]; ok {
		return l, true
	}
	if c, ok := canonical[tag]; ok {
		return c, true
	}
	if tag == "und" {
		return tag, true
	}
	for _, c := range canonical {
		if c == tag {
			return tag, true
		}
	}
	for _, c := range languageNames {
		if c == tag {
			return tag, true
		}
	}
	return "", false
}

var languageNames = map[string]string{
	"czech": "ces", "english": "eng", "slovak": "slk", "german": "deu",
	"french": "fra", "spanish": "spa", "italian": "ita", "polish": "pol",
	"russian": "rus", "ukrainian": "ukr", "hungarian": "hun", "portuguese": "por",
	"dutch": "nld", "swedish": "swe", "norwegian": "nor", "danish": "dan",
	"finnish": "fin", "greek": "ell", "turkish": "tur", "japanese": "jpn",
	"korean": "kor", "chinese": "zho",
}

// ISO 639-2 has two codes for some languages (bibliographic and
// terminology), files use either; ISO 639-1 codes are common too.
var canonical = map[string]string{
	// bibliographic -> terminology
	"alb": "sqi", "arm": "hye", "baq": "eus", "bur": "mya", "chi": "zho",
	"cze": "ces", "dut": "nld", "fre": "fra", "geo": "kat", "ger": "deu",
	"gre": "ell", "ice": "isl", "mac": "mkd", "mao": "mri", "may": "msa",
	"per": "fas", "rum": "ron", "slo": "slk", "tib": "bod", "wel": "cym",
	// ISO 639-1 -> terminology
	"ar": "ara", "bg": "bul", "ca": "cat", "cs": "ces", "da": "dan",
	"de": "deu", "el": "ell", "en": "eng", "es": "spa", "et": "est",
	"eu": "eus", "fa": "fas", "fi": "fin", "fr": "fra", "gl": "glg",
	"he": "heb", "hi": "hin", "hr": "hrv", "hu": "hun", "id": "ind",
	"is": "isl", "it": "ita", "ja": "jpn", "ko": "kor", "lt": "lit",
	"lv": "lav", "ms": "msa", "nb": "nob", "nl": "nld", "nn": "nno",
	"no": "nor", "pl": "pol", "pt": "por", "ro": "ron", "ru": "rus",
	"sk": "slk", "sl": "slv", "sq": "sqi", "sr": "srp", "sv": "swe",
	"th": "tha", "tr": "tur", "uk": "ukr", "vi": "vie", "zh": "zho",
}

func canonicalLanguage(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i] // BCP 47: the language subtag
	}
	if c, ok := canonical[l]; ok {
		return c
	}
	return l
}
