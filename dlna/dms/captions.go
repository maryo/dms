package dms

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A caption is a subtitle file next to a video: named as the video, then
// optional tags, then its extension, as Jellyfin and Kodi take them:
// "Film.srt", "Film.cs.srt", "Film.eng.forced.srt".
type caption struct {
	Path     string // in Server.FS
	Format   string // srt, smi, ass, ssa, vtt
	Language string // canonical ISO 639-2/T, "" when not tagged
	Forced   bool
	SDH      bool
}

// captionFormats are the text formats taken; srt and smi go to renderers
// as they are, the others converted to srt by ffmpeg.
var captionFormats = map[string]bool{"srt": true, "smi": true, "ass": true, "ssa": true, "vtt": true}

// captionsFor finds the captions of the video at videoPath, the most
// wanted first: the preferred languages in their order, then untagged
// ones, then the others; within a language full ones before SDH before
// forced (renderers that take one show only the first).
func (s *Server) captionsFor(videoPath string) []caption {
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
	langRank := func(c caption) int {
		if c.Language == "" {
			return len(s.PreferredSubtitleLanguages)
		}
		for i, l := range s.PreferredSubtitleLanguages {
			if canonicalLanguage(l) == c.Language {
				return i
			}
		}
		return len(s.PreferredSubtitleLanguages) + 1
	}
	kind := func(c caption) int {
		switch {
		case c.Forced:
			return 2
		case c.SDH:
			return 1
		}
		return 0
	}
	sort.SliceStable(ret, func(i, j int) bool {
		if a, b := langRank(ret[i]), langRank(ret[j]); a != b {
			return a < b
		}
		if a, b := kind(ret[i]), kind(ret[j]); a != b {
			return a < b
		}
		return ret[i].Path < ret[j].Path
	})
	return ret
}

// captionType is the caption's type for Samsung renderers: what they are
// sent (other formats are converted to srt).
func (c caption) captionType() string {
	if c.Format == "smi" {
		return "smi"
	}
	return "srt"
}

// captionURL is where the video's n-th caption is served.
func captionURL(host, videoPath string, n int) string {
	return (&url.URL{
		Scheme: "http",
		Host:   host,
		Path:   subtitlePath,
		RawQuery: url.Values{
			"path": {videoPath},
			"n":    {strconv.Itoa(n)},
		}.Encode(),
	}).String()
}

// serveSubtitle serves the n-th caption of the video in path (the first
// without n).
func (me *Server) serveSubtitle(w http.ResponseWriter, r *http.Request) {
	videoPath := me.filePath(r.URL.Query().Get("path"))
	if ignored, err := me.IgnorePath(videoPath); err != nil || ignored {
		http.Error(w, "no such object", http.StatusNotFound)
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	captions := me.captionsFor(videoPath)
	if n < 0 || n >= len(captions) {
		http.Error(w, "no such subtitles", http.StatusNotFound)
		return
	}
	c := captions[n]
	switch c.Format {
	case "srt":
		w.Header().Set("Content-Type", "text/srt")
		http.ServeFileFS(w, r, me.FS, c.Path)
		return
	case "smi":
		w.Header().Set("Content-Type", "smi/caption")
		http.ServeFileFS(w, r, me.FS, c.Path)
		return
	}
	// a text format renderers don't take: as srt
	cmd := exec.Command("ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", me.realFilePath(c.Path), "-f", "srt", "-")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		me.Logger.Info("subtitles to srt", "path", c.Path, "error", err, "ffmpeg", strings.TrimSpace(stderr.String()))
		http.Error(w, "subtitles to srt: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// ffmpeg writes ASS styles as <font> tags, with sizes for the video's
	// pixels; renderers may show them as text. <i> and <b> stay: plain srt
	// files have them too.
	srt := fontTags.ReplaceAll(out.Bytes(), nil)
	w.Header().Set("Content-Type", "text/srt")
	w.Header().Set("Content-Length", strconv.Itoa(len(srt)))
	if r.Method != http.MethodHead {
		w.Write(srt)
	}
}

var fontTags = regexp.MustCompile(`(?i)</?font[^>]*>`)

// setCaptionInfoHeader answers a Samsung renderer's getCaptionInfo.sec
// request header: CaptionInfo.sec with the first caption's URL.
func (me *Server) setCaptionInfoHeader(w http.ResponseWriter, r *http.Request, videoPath string) {
	if r.Header.Get("getCaptionInfo.sec") == "" {
		return
	}
	if len(me.captionsFor(videoPath)) > 0 {
		// as MiniDLNA writes it, not canonicalized ("Captioninfo.sec"):
		// renderers may match it case-sensitively
		w.Header()["CaptionInfo.sec"] = []string{captionURL(r.Host, videoPath, 0)}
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
