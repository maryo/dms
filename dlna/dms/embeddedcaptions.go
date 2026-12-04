package dms

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Embedded subtitles of transcoded videos. A transcode is MPEG-TS, which
// carries no text subtitles renderers show, so the video's embedded text
// subtitles are offered as subtitle files, as files next to a video are:
// extracted by ffmpeg as srt. Extracting reads the whole video, seconds for
// a big one, so it starts when the video is browsed, and the srt is kept in
// SubtitleCachePath.

// embeddedTextCodecs are the subtitle codecs (ffprobe's codec_name) that
// can become srt; bitmap ones (dvd_subtitle, hdmv_pgs_subtitle) can't.
var embeddedTextCodecs = map[string]bool{
	"subrip": true, "srt": true, "ass": true, "ssa": true, "mov_text": true,
	"webvtt": true, "text": true,
}

// embeddedCaptions are the video's embedded text subtitles.
func (s *Server) embeddedCaptions(videoPath string) []caption {
	if s.NoProbe {
		return nil
	}
	info, err := s.ffmpegProbe(videoPath)
	if err != nil || info == nil {
		return nil
	}
	var ret []caption
	for _, st := range info.Streams {
		if st["codec_type"] != "subtitle" {
			continue
		}
		codec, _ := st["codec_name"].(string)
		if !embeddedTextCodecs[codec] {
			continue
		}
		c := caption{Path: videoPath, Format: "srt", Embedded: true, Stream: int(number(st["index"]))}
		if tags, ok := st["tags"].(map[string]interface{}); ok {
			if l, _ := tags["language"].(string); l != "" && l != "und" {
				c.Language = canonicalLanguage(l)
			}
		}
		if d, ok := st["disposition"].(map[string]interface{}); ok {
			c.Forced = number(d["forced"]) == 1
			c.SDH = number(d["hearing_impaired"]) == 1
		}
		ret = append(ret, c)
	}
	return ret
}

// wantsEmbeddedCaptions says whether the video's embedded subtitles are
// offered as files to the profile's renderer: when it gets a transcode.
func (s *Server) wantsEmbeddedCaptions(videoPath string, p *Profile) bool {
	_, transcoded := s.planTranscode(videoPath, p)
	return transcoded
}

// offersCaptions says whether the renderer is given subtitle files for the
// video: not when subtitles are burnt into its transcode, or are in it
// (Matroska).
func (s *Server) offersCaptions(videoPath string, p *Profile) bool {
	plan, transcoded := s.planTranscode(videoPath, p)
	return !transcoded || !plan.burnsIn() && !plan.matroska()
}

// embeddedCaptionText is the embedded subtitle as srt: from the cache, else
// extracted now (or waited for, if being extracted).
func (s *Server) embeddedCaptionText(c caption) ([]byte, error) {
	key, err := s.embeddedCaptionKey(c)
	if err != nil {
		return nil, err
	}
	return s.extractions().do(key, func() ([]byte, error) { return s.extractEmbeddedCaption(c, key) })
}

// prefetchEmbeddedCaptions extracts the video's embedded subtitles in the
// background, one video at a time.
func (s *Server) prefetchEmbeddedCaptions(cs []caption) {
	for _, c := range cs {
		if !c.Embedded {
			continue
		}
		key, err := s.embeddedCaptionKey(c)
		if err != nil {
			continue
		}
		if _, err := os.Stat(s.embeddedCaptionCacheFile(key)); err == nil {
			continue
		}
		c := c
		go func() {
			embeddedPrefetch <- struct{}{}
			defer func() { <-embeddedPrefetch }()
			s.extractions().do(key, func() ([]byte, error) { return s.extractEmbeddedCaption(c, key) })
		}()
	}
}

// embeddedPrefetch limits the background extractions at once: each reads
// a whole video.
var embeddedPrefetch = make(chan struct{}, 1)

func (s *Server) embeddedCaptionKey(c caption) (string, error) {
	fi, err := fs.Stat(s.FS, c.Path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d\x00%d", c.Path, fi.Size(), fi.ModTime().UnixNano(), c.Stream)))
	return hex.EncodeToString(h[:12]), nil
}

func (s *Server) embeddedCaptionCacheFile(key string) string {
	if s.SubtitleCachePath == "" {
		return ""
	}
	return filepath.Join(s.SubtitleCachePath, key+".srt")
}

func (s *Server) extractEmbeddedCaption(c caption, key string) ([]byte, error) {
	cached := s.embeddedCaptionCacheFile(key)
	if cached != "" {
		if b, err := os.ReadFile(cached); err == nil {
			return b, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", s.realFilePath(c.Path), "-map", fmt.Sprintf("0:%d", c.Stream), "-f", "srt", "-")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	began := time.Now()
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("extracting subtitles: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	srt := fontTags.ReplaceAll(out.Bytes(), nil)
	s.Logger.Info("embedded subtitles extracted", "path", c.Path, "stream", c.Stream, "took", time.Since(began).Round(time.Millisecond))
	if cached != "" {
		if err := os.MkdirAll(s.SubtitleCachePath, 0o755); err == nil {
			tmp := cached + ".tmp"
			if os.WriteFile(tmp, srt, 0o644) == nil {
				os.Rename(tmp, cached)
			}
		}
	}
	return srt, nil
}

// extractionGroup runs one extraction per key at a time; who asks for one
// running waits for it.
type extractionGroup struct {
	mu      sync.Mutex
	running map[string]*extraction
}

type extraction struct {
	done chan struct{}
	text []byte
	err  error
}

var (
	extractionsOnce sync.Once
	extractionsAll  *extractionGroup
)

func (s *Server) extractions() *extractionGroup {
	extractionsOnce.Do(func() { extractionsAll = &extractionGroup{running: make(map[string]*extraction)} })
	return extractionsAll
}

func (g *extractionGroup) do(key string, f func() ([]byte, error)) ([]byte, error) {
	g.mu.Lock()
	if e, ok := g.running[key]; ok {
		g.mu.Unlock()
		<-e.done
		return e.text, e.err
	}
	e := &extraction{done: make(chan struct{})}
	g.running[key] = e
	g.mu.Unlock()
	e.text, e.err = f()
	close(e.done)
	g.mu.Lock()
	delete(g.running, key)
	g.mu.Unlock()
	return e.text, e.err
}
