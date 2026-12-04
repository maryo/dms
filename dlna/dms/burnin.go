package dms

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// burnInLead is how long before a seek the subtitles burnt in are read
// from: a subtitle shown then began before it.
const burnInLead = 10 * time.Second

// Subtitles burnt into transcoded video (Transcode BurnInSubtitles):
// image subtitles (Blu-ray's PGS, DVD's VobSub) can't become the text
// subtitle files renderers are given, but they can be drawn into the video
// being transcoded, as Serviio's hard subs and Plex's "burn subtitles" do;
// text subtitles too, for renderers that show no subtitle files. They are
// then always shown.

// imageSubtitleCodecs are subtitle codecs (ffprobe's codec_name) of
// pictures.
var imageSubtitleCodecs = map[string]bool{
	"hdmv_pgs_subtitle": true, "dvd_subtitle": true, "dvb_subtitle": true, "xsub": true,
}

// burnInMode is the profile's TranscodeBurnInSubtitles: "none" (or
// empty), "image" or "all".
func (p *Profile) burnInMode() string {
	return strings.ToLower(p.Transcode.BurnInSubtitles)
}

// wantsBurntIn says whether the subtitles may be burnt in: in a language
// wanted, or not tagged with one (any, when none is wanted); others would
// be there for good, in a language not read.
func (p *Profile) wantsBurntIn(c caption) bool {
	n := len(p.PreferredSubtitleLanguages)
	return n == 0 || p.captionRank(c) < (n+1)*3
}

// subtitlesToBurnIn are the subtitles to burn into the video's transcode,
// as the profile wants (see Profile.Transcode.BurnInSubtitles): an image
// subtitle stream's index (-1 for none), or text subtitles (nil for
// none). "image": the most wanted image subtitles, if they are more
// wanted than any text subtitles it has (embedded or files next to it),
// which renderers are given instead. "all": the most wanted of all.
func (s *Server) subtitlesToBurnIn(videoPath string, streams []map[string]interface{}, p *Profile) (image int, text *caption) {
	mode := p.burnInMode()
	if mode != "image" && mode != "all" {
		return -1, nil
	}
	image, imageRank := -1, 0
	for _, st := range streams {
		if st["codec_type"] != "subtitle" {
			continue
		}
		if codec, _ := st["codec_name"].(string); !imageSubtitleCodecs[codec] {
			continue
		}
		c := caption{}
		if tags, ok := st["tags"].(map[string]interface{}); ok {
			if l, _ := tags["language"].(string); l != "" && l != "und" {
				c.Language = canonicalLanguage(l)
			}
		}
		if d, ok := st["disposition"].(map[string]interface{}); ok {
			c.Forced = number(d["forced"]) == 1
			c.SDH = number(d["hearing_impaired"]) == 1
		}
		if !p.wantsBurntIn(c) {
			continue
		}
		if r := p.captionRank(c); image < 0 || r < imageRank {
			image, imageRank = int(number(st["index"])), r
		}
	}
	texts := s.captionsFor(videoPath, true, p)
	textWins := len(texts) > 0 && (image < 0 || p.captionRank(texts[0]) <= imageRank)
	switch {
	case !textWins:
		return image, nil
	case mode == "all" && p.wantsBurntIn(texts[0]):
		return -1, &texts[0]
	}
	return -1, nil
}

// subtitlesFilter is the ffmpeg filter drawing the text subtitles: libass's
// subtitles filter reading them, as UTF-8 srt (or smi), from a file in
// SubtitleCachePath (the system's temporary folder without it), made once.
func (s *Server) subtitlesFilter(c caption) (string, error) {
	text, err := s.captionText(c)
	if err != nil {
		return "", err
	}
	dir := s.SubtitleCachePath
	if dir == "" {
		dir = os.TempDir()
	}
	sum := sha256.Sum256(text)
	file := filepath.Join(dir, "burn-"+hex.EncodeToString(sum[:8])+"."+c.captionType())
	if _, err := os.Stat(file); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		tmp := file + ".tmp"
		if err := os.WriteFile(tmp, text, 0o644); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, file); err != nil {
			return "", err
		}
	}
	return subtitlesFilterOf(file)
}

// subtitlesFilterOf is the subtitles filter of the file: its name escaped
// for the filter's options ("\", ":") and quoted for the filter graph.
func subtitlesFilterOf(file string) (string, error) {
	name := filepath.ToSlash(file)
	if strings.ContainsAny(name, "'\n") {
		return "", fmt.Errorf("subtitles file %q: a name the filter can't take", file)
	}
	name = strings.NewReplacer(`\`, `\\`, ":", `\:`).Replace(name)
	return "subtitles='filename=" + name + "'", nil
}
