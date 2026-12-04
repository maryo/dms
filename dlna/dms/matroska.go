package dms

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Transcodes into Matroska (for renderers that play it and seek by time,
// see Profile.transcodeContainer) carry all the
// video's subtitles: the files next to it (those in a language wanted
// first, as offered as files), and its embedded ones, text and image,
// copied; the renderer lets one pick them.

// matroskaSubtitle is a subtitle track of a Matroska transcode: a file
// (an input of its own, a UTF-8 copy) or an embedded stream.
type matroskaSubtitle struct {
	file     string // the input; "" for an embedded stream
	stream   int    // the embedded stream's index
	language string // ISO 639-2, "" when untagged; files' only
	forced   bool
	sdh      bool
}

// matroskaSubtitles are the subtitle tracks of the video's Matroska
// transcode, in order: those captionsFor gives (files next to it and
// embedded text ones), then embedded image ones.
func (s *Server) matroskaSubtitles(plan transcodePlan) []matroskaSubtitle {
	videoPath := plan.path
	var subs []matroskaSubtitle
	for _, c := range s.captionsFor(videoPath, true, plan.profile) {
		if c.Embedded {
			subs = append(subs, matroskaSubtitle{stream: c.Stream})
			continue
		}
		text, err := s.captionText(c)
		if err != nil {
			s.Logger.Info("subtitles not in the transcode", "path", c.Path, "error", err)
			continue
		}
		file, err := s.subtitleFile("mkv-", text, c.captionType())
		if err != nil {
			s.Logger.Info("subtitles not in the transcode", "path", c.Path, "error", err)
			continue
		}
		subs = append(subs, matroskaSubtitle{file: file, language: c.Language, forced: c.Forced, sdh: c.SDH})
	}
	if info, err := s.ffmpegProbe(videoPath); err == nil && info != nil {
		for _, st := range info.Streams {
			if codec, _ := st["codec_name"].(string); st["codec_type"] == "subtitle" && imageSubtitleCodecs[codec] {
				subs = append(subs, matroskaSubtitle{stream: int(number(st["index"]))})
			}
		}
	}
	return subs
}

// matroskaSubtitleArgs map the subtitles into the transcode, the files
// being inputs 1, 2, … in order: files as srt, embedded ones copied; the
// first the default track, files tagged with their language and kind.
func matroskaSubtitleArgs(subs []matroskaSubtitle) []string {
	var args []string
	input := 1
	for i, sub := range subs {
		if sub.file != "" {
			args = append(args, "-map", fmt.Sprintf("%d:0", input), fmt.Sprintf("-c:s:%d", i), "srt")
			input++
			if sub.language != "" {
				args = append(args, fmt.Sprintf("-metadata:s:s:%d", i), "language="+sub.language)
			}
		} else {
			args = append(args, "-map", fmt.Sprintf("0:%d", sub.stream), fmt.Sprintf("-c:s:%d", i), "copy")
		}
		var flags []string
		if i == 0 {
			flags = append(flags, "default")
		}
		if sub.forced {
			flags = append(flags, "forced")
		}
		if sub.sdh {
			flags = append(flags, "hearing_impaired")
		}
		disposition := strings.Join(flags, "+")
		if disposition == "" {
			disposition = "0"
		}
		args = append(args, fmt.Sprintf("-disposition:s:%d", i), disposition)
	}
	return args
}

// subtitleFile is a file of the subtitles' text, in SubtitleCachePath (the
// system's temporary folder without it), named by prefix and its content,
// made once.
func (s *Server) subtitleFile(prefix string, text []byte, ext string) (string, error) {
	dir := s.SubtitleCachePath
	if dir == "" {
		dir = os.TempDir()
	}
	sum := sha256.Sum256(text)
	file := filepath.Join(dir, prefix+hex.EncodeToString(sum[:8])+"."+ext)
	if _, err := os.Stat(file); err == nil {
		return file, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, text, 0o644); err != nil {
		return "", err
	}
	return file, os.Rename(tmp, file)
}
