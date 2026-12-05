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
	// "cze", "eng"); the others follow in the file's order.
	PreferredSubtitleLanguages []string
}

// Track is what MakePlan needs of a track.
type Track struct {
	Type     string // video, audio, subtitle, other
	Language string
	Forced   bool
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
// which to keep: all video and audio (and other) tracks, then subtitles:
// the forced ones, then the preferred languages in their order, then the
// rest in the file's order, as many as fit.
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
	rank := func(i int) int {
		t := tracks[i]
		if t.Forced {
			return 0
		}
		lang := canonicalLanguage(t.Language)
		for n, l := range r.PreferredSubtitleLanguages {
			if canonicalLanguage(l) == lang {
				return 1 + n
			}
		}
		return 1 + len(r.PreferredSubtitleLanguages)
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
	for _, i := range subs {
		if rk := rank(i); rk > 0 && rk <= len(r.PreferredSubtitleLanguages) {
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
