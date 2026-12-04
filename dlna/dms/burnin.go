package dms

import (
	"strings"
	"time"
)

// burnInLead is how long before a seek the subtitles burnt in are read
// from: a subtitle shown then began before it.
const burnInLead = 10 * time.Second

// Subtitles burnt into transcoded video (Transcode BurnInSubtitles "image"):
// image subtitles (Blu-ray's PGS, DVD's VobSub) can't become the text
// subtitle files renderers are given, but they can be drawn into the video
// being transcoded, as Serviio's hard subs and Plex's "burn subtitles" do.
// They are then always shown.

// imageSubtitleCodecs are subtitle codecs (ffprobe's codec_name) of
// pictures.
var imageSubtitleCodecs = map[string]bool{
	"hdmv_pgs_subtitle": true, "dvd_subtitle": true, "dvb_subtitle": true, "xsub": true,
}

// burnsInImageSubtitles says whether the profile burns image subtitles into
// its transcodes.
func (p *Profile) burnsInImageSubtitles() bool {
	return strings.EqualFold(p.Transcode.BurnInSubtitles, "image")
}

// imageSubtitleToBurnIn is the index of the video's image subtitle stream
// to burn into its transcode, -1 for none: the most wanted image subtitles,
// if they are more wanted than any text subtitles it has (embedded or
// files next to it), which renderers are given instead.
func (s *Server) imageSubtitleToBurnIn(videoPath string, streams []map[string]interface{}, p *Profile) int {
	best, bestRank := -1, 0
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
		if r := p.captionRank(c); best < 0 || r < bestRank {
			best, bestRank = int(number(st["index"])), r
		}
	}
	if best < 0 {
		return -1
	}
	if text := s.captionsFor(videoPath, true, p); len(text) > 0 && p.captionRank(text[0]) <= bestRank {
		return -1
	}
	return best
}
