// Package languages tells languages by their codes (ISO 639-1, ISO 639-2
// bibliographic and terminology, as files and players have them) and
// English names, for matching subtitles to the languages wanted.
package languages

import "strings"

//go:generate go run ./gen /usr/share/iso-codes/json/iso_639-2.json

type language struct{ alpha2, bibliographic, terminology, name string }

var byTag = func() map[string]string {
	m := map[string]string{}
	for _, l := range table {
		for _, t := range []string{l.alpha2, l.bibliographic, l.terminology, strings.ToLower(l.name)} {
			if t != "" {
				m[t] = l.terminology
			}
		}
	}
	return m
}()

// Canonical is the language's ISO 639-2 terminology code (cs, cze, ces,
// cs-CZ: ces); a code it doesn't know, as it is in lower case.
func Canonical(code string) string {
	l := strings.ToLower(strings.TrimSpace(code))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i] // BCP 47: the language subtag
	}
	if c, ok := byTag[l]; ok {
		return c
	}
	return l
}

// FromTag is the canonical language of a file name tag ("film.cs.srt",
// "film.Czech.srt"): a code or an English name of a language with an ISO
// 639-1 code, or "und"; ok is false for other tags.
func FromTag(tag string) (lang string, ok bool) {
	tag = strings.ToLower(tag)
	if tag == "und" {
		return tag, true
	}
	lang, ok = byTag[tag]
	return lang, ok
}
