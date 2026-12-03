// Package remux makes copies of media files that a renderer cannot play as
// they are, without re-encoding anything: the same video and audio, fewer
// subtitle tracks. Some renderers (older Samsung TVs) crash on seeking in a
// Matroska file with more than 32 tracks.
package remux

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/anacrolix/ffprobe"
)

// Rules say what a renderer can take and what the user prefers.
type Rules struct {
	// The most tracks (video, audio and subtitles together) the renderer
	// takes in one file; 0 for no limit.
	MaxTracks int
	// Subtitle languages to keep first, in this order (ISO 639-2, e.g.
	// "cze", "eng"); the others follow in the file's order.
	PreferredSubtitleLanguages []string
}

// planVersion changes when MakePlan picks differently for the same rules:
// copies made before are not used any more.
const planVersion = 1

// Key identifies the rules in cache file names: other rules, other copies.
func (r Rules) Key() string {
	langs := make([]string, len(r.PreferredSubtitleLanguages))
	for i, l := range r.PreferredSubtitleLanguages {
		langs[i] = canonicalLanguage(l)
	}
	return fmt.Sprintf("v%d-t%d-%s", planVersion, r.MaxTracks, strings.Join(langs, "."))
}

// Stream is what Plan needs of an ffprobe stream.
type Stream struct {
	Index    int
	Type     string // ffprobe codec_type: video, audio, subtitle, attachment, data
	Language string
	Forced   bool
}

// StreamsFromProbe takes the streams out of ffprobe's -show_streams JSON as
// github.com/anacrolix/ffprobe decodes it (numbers as json.Number, or
// float64 once through a JSON cache).
func StreamsFromProbe(streams []map[string]interface{}) []Stream {
	ret := make([]Stream, 0, len(streams))
	for i, s := range streams {
		st := Stream{Index: i}
		if f, err := ffprobe.AnyAsFloat64(s["index"]); err == nil {
			st.Index = int(f)
		}
		st.Type, _ = s["codec_type"].(string)
		if tags, ok := s["tags"].(map[string]interface{}); ok {
			st.Language, _ = tags["language"].(string)
		}
		if d, ok := s["disposition"].(map[string]interface{}); ok {
			f, err := ffprobe.AnyAsFloat64(d["forced"])
			st.Forced = err == nil && f == 1
		}
		ret = append(ret, st)
	}
	return ret
}

// Plan is a copy to make: the input streams to keep, in output order.
type Plan struct {
	Keep []Stream
	// The output subtitle (counted among subtitles) to mark default; -1
	// for none.
	DefaultSubtitle int
}

// MakePlan says whether the file needs a copy under the rules, and which.
// Video and audio are all kept; subtitles: the forced ones, then the
// preferred languages in their order, then the rest in the file's order,
// as many as fit. Attachments (fonts) are kept, they are not tracks; other
// streams (data) are dropped.
func MakePlan(streams []Stream, r Rules) (p Plan, needed bool) {
	var media, subs, attachments []Stream
	for _, s := range streams {
		switch s.Type {
		case "video", "audio":
			media = append(media, s)
		case "subtitle":
			subs = append(subs, s)
		case "attachment":
			attachments = append(attachments, s)
		}
	}
	if r.MaxTracks <= 0 || len(media)+len(subs) <= r.MaxTracks {
		return Plan{}, false
	}

	rank := func(s Stream) int {
		if s.Forced {
			return 0
		}
		lang := canonicalLanguage(s.Language)
		for i, l := range r.PreferredSubtitleLanguages {
			if canonicalLanguage(l) == lang {
				return 1 + i
			}
		}
		return 1 + len(r.PreferredSubtitleLanguages)
	}
	ordered := append([]Stream(nil), subs...)
	stableSortBy(ordered, rank)
	room := r.MaxTracks - len(media)
	if room < 0 {
		room = 0
	}
	if len(ordered) > room {
		ordered = ordered[:room]
	}

	p.DefaultSubtitle = -1
	for i, s := range ordered {
		if rk := rank(s); rk > 0 && rk <= len(r.PreferredSubtitleLanguages) {
			p.DefaultSubtitle = i
			break
		}
	}
	p.Keep = append(append(append(p.Keep, media...), ordered...), attachments...)
	return p, true
}

// FFmpegArgs are the ffmpeg arguments that make the copy: streams copied as
// they are, metadata and chapters kept, subtitle default flags set anew.
func (p Plan) FFmpegArgs(input, output string) []string {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", input}
	sub := 0
	var disp []string
	for _, s := range p.Keep {
		args = append(args, "-map", "0:"+strconv.Itoa(s.Index))
		if s.Type != "subtitle" {
			continue
		}
		var flags []string
		if sub == p.DefaultSubtitle {
			flags = append(flags, "default")
		}
		if s.Forced {
			flags = append(flags, "forced")
		}
		value := "0"
		if len(flags) > 0 {
			value = strings.Join(flags, "+")
		}
		disp = append(disp, "-disposition:s:"+strconv.Itoa(sub), value)
		sub++
	}
	args = append(args, "-c", "copy", "-map_metadata", "0", "-map_chapters", "0")
	args = append(args, disp...)
	return append(args, "-f", "matroska", output)
}

func stableSortBy(s []Stream, key func(Stream) int) {
	// insertion sort: stable, and the lists are short
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && key(s[j]) < key(s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ISO 639-2 has two codes for some languages (bibliographic and
// terminology); files use either.
var terminologyCode = map[string]string{
	"alb": "sqi", "arm": "hye", "baq": "eus", "bur": "mya", "chi": "zho",
	"cze": "ces", "dut": "nld", "fre": "fra", "geo": "kat", "ger": "deu",
	"gre": "ell", "ice": "isl", "mac": "mkd", "mao": "mri", "may": "msa",
	"per": "fas", "rum": "ron", "slo": "slk", "tib": "bod", "wel": "cym",
}

func canonicalLanguage(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if t, ok := terminologyCode[l]; ok {
		return t
	}
	return l
}
