package dms

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/abadojack/whatlanggo"
)

// Subtitle files that don't say their language in their name (02.srt) are
// told it from their text, so that renderers name their track ("English"
// where they would show a bare "Language") and they rank with the
// preferred languages. As Episodist does (whatlang, of which whatlanggo is
// the Go port), but in pieces of about 2000 characters: whatlanggo gets
// longer texts wrong (Czech subtitles of 5000 characters told as Polish,
// of 10000 as Yoruba). The language most pieces are reliably told as, when
// they are two at least and two thirds of them agree; and only a language
// the profile prefers subtitles in (others aren't chosen anyway): else
// untagged as before.
//
// Tried on 321 embedded tracks of known languages and 790 Czech and English
// files: wrong guesses were languages whatlanggo doesn't know (Basque,
// Catalan) told as the nearest it knows, sure of it, and Slovak told as
// Czech with half the pieces agreeing (under two thirds); none was left
// among preferred languages. Two thirds left 108 of the 790 untagged.

type detectedLanguage struct {
	modTime  time.Time
	language string
}

var (
	subtitleNumberLine = regexp.MustCompile(`^\d+$`)
	subtitleTags       = regexp.MustCompile(`<[^>]*>|\{[^}]*\}`)
)

// textLanguage is the language of a subtitle file's text when the profile
// prefers subtitles in it, "" when it can't be told (or the file read).
func (s *Server) textLanguage(c caption, p *Profile) string {
	l := s.fileTextLanguage(c)
	if l == "" || p == nil {
		return ""
	}
	for _, want := range p.PreferredSubtitleLanguages {
		if canonicalLanguage(want) == l {
			return l
		}
	}
	return ""
}

// fileTextLanguage is the language of a subtitle file's text, whatever it
// is, "" when it can't be told.
func (s *Server) fileTextLanguage(c caption) string {
	info, err := fs.Stat(s.FS, c.Path)
	if err != nil {
		return ""
	}
	if v, ok := s.detectedLanguages.Load(c.Path); ok && v.(detectedLanguage).modTime.Equal(info.ModTime()) {
		return v.(detectedLanguage).language
	}
	text, err := s.captionText(c)
	if err != nil {
		return ""
	}
	language, confidence, length := subtitleLanguage(text)
	if s.Logger != nil {
		s.Logger.Debug("subtitle language told from its text", "path", c.Path, "language", language,
			"pieces_agreeing", fmt.Sprintf("%.2f", confidence), "characters", length)
	}
	s.detectedLanguages.Store(c.Path, detectedLanguage{info.ModTime(), language})
	return language
}

// subtitleLanguage tells the language of srt text (its lines, without
// numbers, times and tags; up to ten pieces), with the share of the pieces
// told as it and the text's length.
func subtitleLanguage(srt []byte) (string, float64, int) {
	const piece, pieces = 2000, 10
	var texts []string
	var text strings.Builder
	length := 0
	lines := bufio.NewScanner(bytes.NewReader(srt))
	lines.Buffer(make([]byte, 64*1024), 1024*1024)
	for lines.Scan() && len(texts) < pieces {
		l := strings.TrimSpace(lines.Text())
		if l == "" || subtitleNumberLine.MatchString(l) || strings.Contains(l, "-->") {
			continue
		}
		text.WriteString(subtitleTags.ReplaceAllString(l, ""))
		text.WriteByte(' ')
		if text.Len() >= piece {
			texts = append(texts, text.String())
			length += text.Len()
			text.Reset()
		}
	}
	// the rest a piece when there is no other, or it is long enough
	if text.Len() >= piece/2 || (len(texts) == 0 && text.Len() > 0) {
		texts = append(texts, text.String())
		length += text.Len()
	}
	votes := map[string]int{}
	best := ""
	for _, t := range texts {
		info := whatlanggo.Detect(t)
		if !info.IsReliable() {
			continue
		}
		l := canonicalLanguage(info.Lang.Iso6393())
		votes[l]++
		if votes[l] > votes[best] {
			best = l
		}
	}
	if len(texts) < 2 {
		return "", 0, length
	}
	share := float64(votes[best]) / float64(len(texts))
	if best == "" || share < 2.0/3 {
		return "", share, length
	}
	return best, share, length
}
