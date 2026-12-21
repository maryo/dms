package dms

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/dms/dlna"
	"github.com/anacrolix/dms/misc"
	"github.com/anacrolix/dms/mkvseek"
	"github.com/anacrolix/dms/transcode"
)

// Transcodes into Matroska (Transcode Format "mkv") carry all the video's
// subtitles (files next to it, and its embedded ones) and its audio, which
// the renderer lets one pick, and switch subtitles off. Their index is made
// up front (see package mkvseek), so that renderers seeking by it fetch
// the bytes it points at: an older Samsung TV seeks in Matroska only so,
// and shows subtitles in it only at a time scale of 1 ms.

// The rate of Matroska transcodes when a profile doesn't fix one
// (Transcode MuxRateMbps): less room than "ts-bytes" (twice the source's
// bitrate, not 3.5 times), as the clusters' slots are padded and a
// renderer fills its buffer sooner with less padding; the video gets half
// of it, so that a cluster's peaks fit its slot.
const (
	DefaultMatroskaVideoRateFactor = 2.0
	DefaultMatroskaRateMinMbps     = 4
)

// matroskaRate is the rate (bits per second) of the plan's Matroska
// transcode.
func matroskaRate(p *Profile, plan transcodePlan) int64 {
	if p.Transcode.MuxRateMbps > 0 {
		return int64(p.Transcode.MuxRateMbps * 1e6)
	}
	orDefault := func(v, d float64) float64 {
		if v > 0 {
			return v
		}
		return d
	}
	factor := orDefault(p.Transcode.VideoRateFactor, DefaultMatroskaVideoRateFactor)
	minMbps := orDefault(p.Transcode.MuxRateMinMbps, DefaultMatroskaRateMinMbps)
	maxMbps := max(orDefault(p.Transcode.MuxRateMaxMbps, DefaultTranscodeMuxRateMaxMbps), minMbps)
	mbps := float64(plan.bitrate) * factor * 4 / 3 / 1e6
	return int64(min(max(mbps, minMbps), maxMbps) * 1e6)
}

// matroskaLayout is the layout of the plan's Matroska transcode.
func matroskaLayout(p *Profile, plan transcodePlan) mkvseek.Layout {
	return mkvseek.NewLayout(plan.duration.Seconds(), matroskaRate(p, plan)/8)
}

// matroskaSubtitle is a subtitle track of a Matroska transcode: a file
// (an input of its own, a UTF-8 copy) or an embedded stream.
type matroskaSubtitle struct {
	file     string // the input; "" for an embedded stream
	stream   int    // the embedded stream's index
	image    bool   // an embedded image stream (copied), else text (as srt)
	language string // ISO 639-2, "" when untagged; files' only
	forced   bool
	sdh      bool
}

// matroskaSubtitles are the subtitle tracks of the video's Matroska
// transcode, in order: those captionsFor gives (files next to it and
// embedded text ones, the most wanted first), then embedded image ones.
func (s *Server) matroskaSubtitles(videoPath string, p *Profile) []matroskaSubtitle {
	var subs []matroskaSubtitle
	for _, c := range s.captionsFor(videoPath, true, p) {
		if c.Embedded {
			subs = append(subs, matroskaSubtitle{stream: c.Stream})
			continue
		}
		text, err := s.captionText(c)
		if err != nil {
			s.Logger.Info("subtitles not in the transcode", "path", c.Path, "error", err)
			continue
		}
		file, err := s.subtitleFile(c.Path, text, c.captionType())
		if err != nil {
			s.Logger.Info("subtitles not in the transcode", "path", c.Path, "error", err)
			continue
		}
		// a file not saying its language told it from its text (here
		// alone: only a track's language is shown, not the files'
		// offered when browsing)
		language := c.Language
		if language == "" {
			language = s.textLanguage(c, p)
		}
		subs = append(subs, matroskaSubtitle{file: file, language: language, forced: c.Forced, sdh: c.SDH})
	}
	if info, err := s.ffmpegProbe(videoPath); err == nil && info != nil {
		for _, st := range info.Streams {
			if codec, _ := st["codec_type"].(string); codec != "subtitle" {
				continue
			}
			if codec, _ := st["codec_name"].(string); imageSubtitleCodecs[codec] {
				subs = append(subs, matroskaSubtitle{stream: int(number(st["index"])), image: true})
			}
		}
	}
	return subs
}

// matroskaSubtitleArgs map the subtitles into the transcode, the files
// being inputs 1, 2, … in order: files and embedded text as srt, embedded
// images copied; the first the default track, files tagged with their
// language and kind.
func matroskaSubtitleArgs(subs []matroskaSubtitle) []string {
	var args []string
	input := 1
	for i, sub := range subs {
		codec := "srt"
		switch {
		case sub.file != "":
			args = append(args, "-map", fmt.Sprintf("%d:0", input))
			input++
			if sub.language != "" {
				args = append(args, fmt.Sprintf("-metadata:s:s:%d", i), "language="+sub.language)
			}
		case sub.image:
			args = append(args, "-map", fmt.Sprintf("0:%d", sub.stream))
			codec = "copy"
		default:
			args = append(args, "-map", fmt.Sprintf("0:%d", sub.stream))
		}
		args = append(args, fmt.Sprintf("-c:s:%d", i), codec)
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

// matroskaTranscodeArgs are ffmpeg's arguments for the plan's Matroska
// transcode from start (a cluster's time): live Matroska (re-clustered by
// mkvseek), key frames forced every cluster, a time scale of 1 ms, the
// video under half of the rate.
func matroskaTranscodeArgs(path string, plan transcodePlan, subs []matroskaSubtitle, start time.Duration, rate int64) []string {
	args := []string{"ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error"}
	seek := func() {
		if start > 0 {
			args = append(args, "-ss", misc.FormatDurationSexagesimal(start))
		}
	}
	seek()
	args = append(args, "-i", path)
	for _, sub := range subs {
		if sub.file != "" {
			seek()
			args = append(args, "-i", sub.file)
		}
	}
	args = append(args, "-map", fmt.Sprintf("0:%d", plan.video))
	if plan.audio >= 0 {
		args = append(args, "-map", fmt.Sprintf("0:%d", plan.audio))
	}
	video := strconv.FormatInt(rate/2, 10)
	args = append(args, plan.videoArgs...)
	args = append(args, "-maxrate", video, "-bufsize", video,
		"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", mkvseek.ClusterSeconds))
	if plan.audio >= 0 {
		args = append(args, plan.audioArgs...)
	}
	args = append(args, matroskaSubtitleArgs(subs)...)
	if start > 0 {
		// the file's times, not from 0 at each seek
		args = append(args, "-output_ts_offset", strconv.FormatFloat(start.Seconds(), 'f', 3, 64))
	}
	return append(args, "-timestamp_scale", "1000000", "-f", "matroska", "pipe:")
}

// matroskaHeads keeps the heads of Matroska transcodes (made from ffmpeg's
// header once), by file, profile and layout.
var matroskaHeads sync.Map

// matroskaHead is the head of the transcode: ffmpeg's header from its
// output, the Cues, as the layout says.
func (me *Server) matroskaHead(key string, args []string, layout mkvseek.Layout) ([]byte, error) {
	if h, ok := matroskaHeads.Load(key); ok {
		return h.([]byte), nil
	}
	out, err := transcode.Pipe(args, nil)
	if err != nil {
		return nil, err
	}
	ebml, tracks, err := mkvseek.Probe(out)
	out.Close()
	if err != nil {
		return nil, err
	}
	head, err := layout.Head(ebml, tracks)
	if err != nil {
		return nil, err
	}
	matroskaHeads.Store(key, head)
	return head, nil
}

// serveMatroskaTranscode serves the plan's Matroska transcode for a
// profile with Transcode Format "mkv": its head, then its clusters from
// the one a byte range starts in.
func (me *Server) serveMatroskaTranscode(w http.ResponseWriter, r *http.Request, path string, p *Profile, plan transcodePlan) {
	plan = byteSeekPlan(p, plan)
	layout := matroskaLayout(p, plan)
	rate := matroskaRate(p, plan)
	h := w.Header()
	h.Set("Content-Type", "video/x-matroska")
	h.Set("Accept-Ranges", "bytes")
	h.Set(dlna.TransferModeDomain, "Streaming")
	h.Set(dlna.ContentFeaturesDomain, dlna.ContentFeatures{SupportRange: true, Transcoded: true}.String())
	start, end, status := int64(0), layout.Size-1, http.StatusOK
	if rh := r.Header.Get("Range"); rh != "" {
		var ok bool
		if start, end, ok = parseByteRange(rh, layout.Size); !ok {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", layout.Size))
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		status = http.StatusPartialContent
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, layout.Size))
	}
	length := end - start + 1
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	file := me.realFilePath(path)
	subs := me.matroskaSubtitles(path, p)
	key := fmt.Sprintf("%s\x00%s\x00%d\x00%d", path, p.Name, layout.Size, len(subs))
	head, err := me.matroskaHead(key, matroskaTranscodeArgs(file, plan, subs, 0, rate), layout)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	k := layout.ClusterAt(start)
	at := time.Duration(k*mkvseek.ClusterSeconds) * time.Second
	logFile := me.transcodeLog(path)
	if logFile != nil {
		defer logFile.Close()
	}
	out, err := transcode.Pipe(matroskaTranscodeArgs(file, plan, subs, at, rate), logFile)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer out.Close()
	clusters := mkvseek.NewClusters(out, layout, k)
	var body io.Reader
	if start < layout.Base {
		body = io.MultiReader(strings.NewReader(string(head[start:])), clusters)
	} else {
		if _, err := io.CopyN(io.Discard, clusters, start-layout.ClusterStart(k)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		body = clusters
	}
	w.WriteHeader(status)
	began := time.Now()
	n, _ := io.Copy(w, io.LimitReader(body, length))
	me.Logger.Debug("matroska transcode served", "path", path, "from", at, "subtitles", len(subs),
		"bytes", n, "of", length, "took", time.Since(began).Round(10*time.Millisecond), "overflows", clusters.Overflows)
}
