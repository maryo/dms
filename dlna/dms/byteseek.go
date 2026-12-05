package dms

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/dms/dlna"
	"github.com/anacrolix/dms/transcode"
)

// Transcodes seeking by bytes (Transcode Format "ts-bytes"), for renderers
// that seek only so (an older Samsung TV shows no time and no seek bar on a
// transcode seeking by time): MPEG-TS at a constant rate, padded by the
// muxer, so that its size is the rate times the duration and a byte offset
// is a time, exactly. A byte range is served as ffmpeg's output from that
// time, cut or padded with null packets to the length asked.

// The constant rate of byte-seeking transcodes when a profile doesn't fix
// one (Transcode MuxRateMbps). The video is capped at the source's bitrate
// times DefaultTranscodeVideoRateFactor: x264 at CRF 18 takes about 2.4
// times what HEVC did (measured), more in hard scenes; the CRF sets the
// quality under the cap. The video gets three quarters of the rate, the
// rest is for the audio and the container; the rate is kept within the
// minimum and the maximum. A lower rate seeks faster: the renderer fills
// its buffer sooner.
const (
	DefaultTranscodeVideoRateFactor = 3.5
	DefaultTranscodeMuxRateMinMbps  = 6
	DefaultTranscodeMuxRateMaxMbps  = 40
)

const tsPacket = 188

// byteSeekPlan is the plan for a byte-seeking profile: everything
// transcoded. A stream copied from a seek starts at the source's keyframe
// before it (audio up to seconds before the video), which puts the
// timestamps off the bytes; transcoded, both start at the time asked.
func (p *Profile) byteSeekPlan(plan transcodePlan) transcodePlan {
	if p.seeksByBytes() {
		plan.transcodeVideo = true
		plan.transcodeAudio = plan.audio >= 0
	}
	return plan
}

// seeksByBytes says whether the profile's transcodes seek by bytes.
func (p *Profile) seeksByBytes() bool {
	return p.transcodeFormat() == "ts-bytes"
}

// muxRate is the constant rate (bits per second) of a byte-seeking
// transcode of the plan's file.
func (p *Profile) muxRate(plan transcodePlan) int64 {
	if p.Transcode.MuxRateMbps > 0 {
		return int64(p.Transcode.MuxRateMbps * 1e6)
	}
	orDefault := func(v, d float64) float64 {
		if v > 0 {
			return v
		}
		return d
	}
	factor := orDefault(p.Transcode.VideoRateFactor, DefaultTranscodeVideoRateFactor)
	minMbps := orDefault(p.Transcode.MuxRateMinMbps, DefaultTranscodeMuxRateMinMbps)
	maxMbps := max(orDefault(p.Transcode.MuxRateMaxMbps, DefaultTranscodeMuxRateMaxMbps), minMbps)
	videoCap := float64(plan.bitrate) * factor
	mbps := videoCap * 4 / 3 / 1e6 // the video gets three quarters
	return int64(min(max(mbps, minMbps), maxMbps) * 1e6)
}

// byteSeekSize is the size of a byte-seeking transcode: whole packets of
// the rate times the duration.
func byteSeekSize(rate int64, d time.Duration) int64 {
	n := int64(d.Seconds() * float64(rate) / 8)
	return n / tsPacket * tsPacket
}

// byteSeekTime is the time at a byte offset of a transcode at the rate.
func byteSeekTime(rate, offset int64) time.Duration {
	return time.Duration(float64(offset) * 8 / float64(rate) * float64(time.Second))
}

// parseByteRange reads "bytes=a-b" (b optional) for a file of the size.
func parseByteRange(h string, size int64) (start, end int64, ok bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(h), "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	a, b, _ := strings.Cut(spec, "-")
	start, err := strconv.ParseInt(strings.TrimSpace(a), 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end = size - 1
	if b = strings.TrimSpace(b); b != "" {
		if end, err = strconv.ParseInt(b, 10, 64); err != nil || end < start {
			return 0, 0, false
		}
		end = min(end, size-1)
	}
	return start, end, true
}

// serveByteSeekTranscode serves the transcode for a byte-seeking profile.
func (me *Server) serveByteSeekTranscode(w http.ResponseWriter, r *http.Request, path string, p *Profile, plan transcodePlan) {
	plan = p.byteSeekPlan(plan)
	rate := p.muxRate(plan)
	size := byteSeekSize(rate, plan.duration)
	if size <= 0 {
		http.Error(w, "unknown duration", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "video/mpeg")
	h.Set("Accept-Ranges", "bytes")
	h.Set(dlna.TransferModeDomain, "Streaming")
	h.Set(dlna.ContentFeaturesDomain, dlna.ContentFeatures{
		ProfileName:  plan.dlnaProfileName(),
		SupportRange: true,
		Transcoded:   true,
	}.String())
	start, end, status := int64(0), size-1, http.StatusOK
	if rh := r.Header.Get("Range"); rh != "" {
		var ok bool
		if start, end, ok = parseByteRange(rh, size); !ok {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		status = http.StatusPartialContent
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	length := end - start + 1
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	at := byteSeekTime(rate, start)
	args := me.profileTranscodeArgs(me.realFilePath(path), plan, at, 0, rate)
	logFile := me.transcodeLog(path)
	if logFile != nil {
		defer logFile.Close()
	}
	out, err := transcode.Pipe(args, logFile)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer out.Close()
	w.WriteHeader(status)
	began := time.Now()
	fb := &firstByte{r: io.LimitReader(out, length)}
	n, err := io.Copy(w, fb)
	if err == nil && n < length {
		// the output ended short of the size: null packets for the rest
		padNullPackets(w, length-n)
	}
	me.Logger.Debug("byte-seeking transcode served", "path", path, "from", at.Round(10*time.Millisecond),
		"first_byte", fb.at.Sub(began).Round(time.Millisecond),
		"bytes", n, "of", length, "seconds", (time.Duration(float64(n) * 8 / float64(rate) * float64(time.Second))).Round(10*time.Millisecond),
		"took", time.Since(began).Round(10*time.Millisecond))
}

// padNullPackets writes n bytes of MPEG-TS null packets (PID 0x1FFF).
func padNullPackets(w io.Writer, n int64) {
	var pkt [tsPacket]byte
	pkt[0], pkt[1], pkt[2], pkt[3] = 0x47, 0x1F, 0xFF, 0x10
	for i := 4; i < tsPacket; i++ {
		pkt[i] = 0xFF
	}
	for n > 0 {
		m := min(n, tsPacket)
		if _, err := w.Write(pkt[:m]); err != nil {
			return
		}
		n -= m
	}
}

// transcodeLogPath is the pattern with the name for [tsname], ending in
// .log: the name may be a video's, with its extension ("" without a
// pattern).
func transcodeLogPath(pattern, name string) string {
	p := strings.Replace(pattern, "[tsname]", name, -1)
	if p == "" || strings.EqualFold(filepath.Ext(p), ".log") {
		return p
	}
	return p + ".log"
}

// transcodeLog is the file ffmpeg's errors go to (TranscodeLogPattern);
// nil without one.
func (me *Server) transcodeLog(path string) *os.File {
	p := transcodeLogPath(me.TranscodeLogPattern, filepath.Join(profileTranscode, filepath.Base(path)))
	if p == "" {
		return nil
	}
	os.MkdirAll(filepath.Dir(p), 0o750)
	f, err := os.Create(p)
	if err != nil {
		me.Logger.Info("couldn't create transcode log file", "error", err)
		return nil
	}
	return f
}

// firstByte notes when the first bytes were read.
type firstByte struct {
	r  io.Reader
	at time.Time
}

func (f *firstByte) Read(b []byte) (int, error) {
	n, err := f.r.Read(b)
	if n > 0 && f.at.IsZero() {
		f.at = time.Now()
	}
	return n, err
}
