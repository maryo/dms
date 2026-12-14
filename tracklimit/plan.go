// Package tracklimit serves Matroska files to renderers that take fewer
// tracks than the files have (an older Samsung TV crashes on seeking in a
// file with more than 32), without copying anything: the Tracks element at
// the start of the file is sent rewritten, with fewer subtitle tracks and
// an EBML Void element where the rest were, so that the file keeps its size
// and everything after the Tracks element stays where it was. The blocks of
// the tracks left out are still in the clusters; Matroska players skip
// blocks of tracks they don't know.
package tracklimit

import (
	"fmt"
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
}

// Track is what MakePlan needs of a track.
type Track struct {
	Type     string // video, audio, subtitle, other
	Language string
	Forced   bool
	SDH      bool // for the deaf and hard of hearing
}

// Plan is the tracks to keep, as indexes into the file's tracks, in the
// order to list them.
type Plan struct {
	Keep []int
	// The subtitle track (an index into the file's tracks) to mark default;
	// -1 for none. The other subtitle tracks are marked not default.
	DefaultSubtitle int
}

// MakePlan says whether the file needs fewer tracks under the rules, and
// which to keep: all video and audio (and other) tracks, then subtitles,
// as many as fit: the preferred languages in their order, then untagged,
// then the others; within a language full ones before SDH before forced
// (forced ones translate only a few lines and signs), else in the file's
// order.
func MakePlan(tracks []Track, r Rules) (p Plan, needed bool) {
	if r.MaxTracks <= 0 || len(tracks) <= r.MaxTracks {
		return Plan{}, false
	}
	var subs []int
	for i, t := range tracks {
		if t.Type == "subtitle" {
			subs = append(subs, i)
		} else {
			p.Keep = append(p.Keep, i)
		}
	}
	preferred := len(r.PreferredSubtitleLanguages)
	language := func(i int) int {
		lang := canonicalLanguage(tracks[i].Language)
		for n, l := range r.PreferredSubtitleLanguages {
			if canonicalLanguage(l) == lang {
				return n
			}
		}
		if lang == "" || lang == "und" {
			return preferred
		}
		return preferred + 1
	}
	rank := func(i int) int {
		kind := 0
		switch {
		case tracks[i].Forced:
			kind = 2
		case tracks[i].SDH:
			kind = 1
		}
		return language(i)*3 + kind
	}
	// insertion sort: stable, and the lists are short
	for i := 1; i < len(subs); i++ {
		for j := i; j > 0 && rank(subs[j]) < rank(subs[j-1]); j-- {
			subs[j], subs[j-1] = subs[j-1], subs[j]
		}
	}
	room := r.MaxTracks - len(p.Keep)
	if room < 0 {
		room = 0
	}
	if len(subs) > room {
		subs = subs[:room]
	}
	p.DefaultSubtitle = -1
	// a forced one has its own flag
	for _, i := range subs {
		if language(i) < preferred && !tracks[i].Forced {
			p.DefaultSubtitle = i
			break
		}
	}
	p.Keep = append(p.Keep, subs...)
	return p, true
}

func canonicalLanguage(l string) string { return languages.Canonical(l) }

// Key identifies the rules, e.g. for caching plans.
func (r Rules) Key() string {
	langs := make([]string, len(r.PreferredSubtitleLanguages))
	for i, l := range r.PreferredSubtitleLanguages {
		langs[i] = canonicalLanguage(l)
	}
	return fmt.Sprintf("t%d-%s", r.MaxTracks, strings.Join(langs, "."))
}
