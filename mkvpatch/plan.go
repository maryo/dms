package mkvpatch

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/anacrolix/dms/languages"
)

// Rules say what a renderer can take and what the user prefers.
type Rules struct {
	// The most tracks in one file; 0 for no limit.
	MaxTracks int
	// Subtitle languages to keep first, in this order (ISO 639-2, e.g.
	// "cze", "eng"); untagged ones follow, then the others.
	PreferredSubtitleLanguages []string
	// The original audio first: the track flagged so, else (no track is)
	// named so ("English [Original]").
	PreferOriginalAudio bool
	// Audio languages first, after the original; and last, as they are
	// often dubbed.
	PreferredAudioLanguages, AvoidedAudioLanguages []string
}

// Track is what MakePlan needs of a track.
type Track struct {
	Type     string // video, audio, subtitle, other
	Language string
	Name     string
	Forced   bool
	SDH      bool // for the deaf and hard of hearing
	Default  bool
	Original bool // in the language of the video's content
}

// Plan is the tracks to keep, as indexes into the file's tracks, in the
// order to list them, and those to mark default.
type Plan struct {
	Keep []int
	// Whether the audio tracks are ordered and their default flags set:
	// DefaultAudio's (an index into the file's tracks) on, the others off.
	Audio        bool
	DefaultAudio int
	// The same of the subtitle tracks; DefaultSubtitle -1 for none.
	Subtitles       bool
	DefaultSubtitle int
}

// MakePlan says whether the file is to be served with its tracks changed
// under the rules, and how.
//
// Audio tracks, under audio rules: the original first, then the preferred
// languages in their order, then the others, then the avoided languages,
// else in the file's order. The first is the default.
//
// Subtitle tracks, under subtitle languages or when there are more tracks
// than the renderer takes: the preferred languages in their order, then
// untagged, then the others; within a language full ones before SDH before
// forced (forced ones translate only a few lines and signs), else in the
// file's order; as many as fit. The default is the first full (or SDH) one
// in a preferred language, though not in that of the audio heard nor in
// one preferred after it: no subtitles for what one understands; else a
// forced one in the audio's language, for what is in another.
//
// Tracks stay in their places, by kind: audio where audio was, subtitles
// where subtitles were.
func MakePlan(tracks []Track, r Rules) (p Plan, needed bool) {
	limit := r.MaxTracks > 0 && len(tracks) > r.MaxTracks
	p.Subtitles = limit || len(r.PreferredSubtitleLanguages) > 0
	p.Audio = r.PreferOriginalAudio || len(r.PreferredAudioLanguages) > 0 || len(r.AvoidedAudioLanguages) > 0
	if !p.Subtitles && !p.Audio {
		return Plan{}, false
	}
	var audio, subs []int
	others := 0
	for i, t := range tracks {
		switch t.Type {
		case "audio":
			audio = append(audio, i)
		case "subtitle":
			subs = append(subs, i)
		default:
			others++
		}
	}
	if p.Audio {
		sortBy(audio, audioRank(tracks, r))
	}
	if p.Subtitles {
		sortBy(subs, subtitleRank(tracks, r.PreferredSubtitleLanguages))
	}
	if limit {
		room := max(r.MaxTracks-others-len(audio), 0)
		if len(subs) > room {
			subs = subs[:room]
		}
	}
	a, s := 0, 0
	for i, t := range tracks {
		switch {
		case t.Type == "audio":
			p.Keep = append(p.Keep, audio[a])
			a++
		case t.Type != "subtitle":
			p.Keep = append(p.Keep, i)
		case s < len(subs):
			p.Keep = append(p.Keep, subs[s])
			s++
		}
	}
	p.DefaultAudio, p.DefaultSubtitle = -1, -1
	heard := -1 // the audio track played
	if p.Audio && len(audio) > 0 {
		p.DefaultAudio, heard = audio[0], audio[0]
	} else {
		for _, i := range audio {
			if tracks[i].Default {
				heard = i
				break
			}
		}
		if heard < 0 && len(audio) > 0 {
			heard = audio[0]
		}
	}
	if p.Subtitles {
		p.DefaultSubtitle = defaultSubtitle(tracks, subs, heard, r.PreferredSubtitleLanguages)
	}
	return p, limit || p.changes(tracks)
}

// PreferredAudio is the audio track (an index into tracks) played under
// the rules, as MakePlan orders them; -1 if there are no audio rules (or no
// audio tracks): the file's default then.
func PreferredAudio(tracks []Track, r Rules) int {
	if !r.PreferOriginalAudio && len(r.PreferredAudioLanguages) == 0 && len(r.AvoidedAudioLanguages) == 0 {
		return -1
	}
	var audio []int
	for i, t := range tracks {
		if t.Type == "audio" {
			audio = append(audio, i)
		}
	}
	if len(audio) == 0 {
		return -1
	}
	sortBy(audio, audioRank(tracks, r))
	return audio[0]
}

// changes says whether the plan changes the file's tracks: their order or
// default flags.
func (p Plan) changes(tracks []Track) bool {
	for n, i := range p.Keep {
		t := tracks[i]
		switch {
		case n != i:
			return true
		case p.Audio && t.Type == "audio" && t.Default != (i == p.DefaultAudio):
			return true
		case p.Subtitles && t.Type == "subtitle" && t.Default != (i == p.DefaultSubtitle):
			return true
		}
	}
	return false
}

// sortBy sorts the track indexes by rank, keeping the order of equals (an
// insertion sort: the lists are short).
func sortBy(ix []int, rank func(int) int) {
	for i := 1; i < len(ix); i++ {
		for j := i; j > 0 && rank(ix[j]) < rank(ix[j-1]); j-- {
			ix[j], ix[j-1] = ix[j-1], ix[j]
		}
	}
}

// languageIndex is the language's place among langs; -1 if it isn't
// there.
func languageIndex(langs []string, l string) int {
	l = canonicalLanguage(l)
	for n, x := range langs {
		if canonicalLanguage(x) == l {
			return n
		}
	}
	return -1
}

func subtitleRank(tracks []Track, preferred []string) func(int) int {
	return func(i int) int {
		lang := languageIndex(preferred, tracks[i].Language)
		if lang < 0 {
			lang = len(preferred) + 1
			if l := canonicalLanguage(tracks[i].Language); l == "" || l == "und" {
				lang = len(preferred)
			}
		}
		kind := 0
		switch {
		case tracks[i].Forced:
			kind = 2
		case tracks[i].SDH:
			kind = 1
		}
		return lang*3 + kind
	}
}

func audioRank(tracks []Track, r Rules) func(int) int {
	flagged := false
	for _, t := range tracks {
		if t.Type == "audio" && t.Original {
			flagged = true
		}
	}
	return func(i int) int {
		t := tracks[i]
		original := t.Original
		if !flagged {
			original = namedOriginal(t.Name)
		}
		if r.PreferOriginalAudio && original {
			return 0
		}
		if n := languageIndex(r.PreferredAudioLanguages, t.Language); n >= 0 {
			return 1 + n
		}
		if languageIndex(r.AvoidedAudioLanguages, t.Language) >= 0 {
			return 2 + len(r.PreferredAudioLanguages)
		}
		return 1 + len(r.PreferredAudioLanguages)
	}
}

// originalNames are what track names say an original is in, in some
// languages; "v.o." (Spanish, French: versión original) only after no
// letter.
var originalNames = regexp.MustCompile(`(?i)original|originál|oryginał|оригинал|(^|[^\pL])v\.o\.`)

func namedOriginal(name string) bool { return originalNames.MatchString(name) }

// defaultSubtitle is the subtitle track (of subs, in their order) to mark
// default, with the audio track heard (-1: none); -1 for none.
func defaultSubtitle(tracks []Track, subs []int, heard int, preferred []string) int {
	// languages preferred to the audio's: understood less
	below := len(preferred)
	if heard >= 0 {
		if n := languageIndex(preferred, tracks[heard].Language); n >= 0 {
			below = n
		}
	}
	for _, i := range subs {
		if n := languageIndex(preferred, tracks[i].Language); n >= 0 && n < below && !tracks[i].Forced {
			return i
		}
	}
	if below < len(preferred) {
		for _, i := range subs {
			if tracks[i].Forced && languageIndex(preferred, tracks[i].Language) == below {
				return i
			}
		}
	}
	return -1
}

func canonicalLanguage(l string) string { return languages.Canonical(l) }

// Key identifies the rules, e.g. for caching plans.
func (r Rules) Key() string {
	langs := func(l []string) string {
		c := make([]string, len(l))
		for i, x := range l {
			c[i] = canonicalLanguage(x)
		}
		return strings.Join(c, ".")
	}
	return fmt.Sprintf("t%d-%s-o%t-%s-%s", r.MaxTracks, langs(r.PreferredSubtitleLanguages),
		r.PreferOriginalAudio, langs(r.PreferredAudioLanguages), langs(r.AvoidedAudioLanguages))
}
