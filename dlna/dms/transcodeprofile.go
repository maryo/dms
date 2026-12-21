package dms

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/ffprobe"

	"github.com/anacrolix/dms/dlna"
	"github.com/anacrolix/dms/misc"
	"github.com/anacrolix/dms/mkvpatch"
	"github.com/anacrolix/dms/transcode"
	"github.com/anacrolix/dms/upnpav"
)

// profileTranscode is the transcode= of res URLs transcoding for the
// renderer's profile.
const profileTranscode = "profile"

// profileTranscodeResource is the res of the transcode for the profile,
// the only one: renderers take what they like of those listed. It seeks by
// time, or by bytes for profiles with Transcode Format "ts-bytes" (then
// size and rate are its exact size and constant rate).
func profileTranscodeResource(host string, query url.Values, p *Profile, dlnaProfileName, resolution, duration string, size, rate int64) upnpav.Resource {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("transcode", profileTranscode)
	bytes := p.SeeksByBytes()
	mime := "video/mpeg"
	if p.Matroska() {
		mime, dlnaProfileName = "video/x-matroska", ""
	}
	res := upnpav.Resource{
		ProtocolInfo: "http-get:*:" + mime + ":" + dlna.ContentFeatures{
			ProfileName:     dlnaProfileName,
			SupportTimeSeek: !bytes,
			SupportRange:    bytes,
			Transcoded:      true,
		}.String(),
		URL:        (&url.URL{Scheme: "http", Host: host, Path: resPath, RawQuery: q.Encode()}).String(),
		Resolution: resolution,
		Duration:   duration,
	}
	if bytes && size > 0 {
		res.Size = uint64(size)
		// its constant rate, bits per second as dms gives files'
		res.Bitrate = uint(rate)
	}
	return res
}

// transcodePlan is what of a file to transcode for a profile.
type transcodePlan struct {
	video, audio                   int // stream indexes; -1 for none
	audioDefault                   bool
	audioCodec                     string
	transcodeVideo, transcodeAudio bool
	// Into MPEG-TS, though nothing is transcoded: the renderer doesn't
	// take the container.
	remux                bool
	videoArgs, audioArgs []string // ffmpeg's, for what is transcoded
	duration             time.Duration
	bitrate              int64 // the file's, bits per second; 0 if unknown
	// An image subtitle stream burnt into the video; -1 for none.
	burnIn int
	// Text subtitles burnt into the video; nil for none. Their letters'
	// height, in percent of the picture's.
	burnText     *caption
	burnTextSize float64
}

// burnsIn says whether subtitles are burnt into the video.
func (plan transcodePlan) burnsIn() bool {
	return plan.burnIn >= 0 || plan.burnText != nil
}

// dlnaProfileName is the DLNA profile of the MPEG-TS made, by its audio:
// renderers (older Samsung TVs) skip a transcode without one. The names
// are Jellyfin's for H.264 in MPEG-TS.
func (p transcodePlan) dlnaProfileName() string {
	audio := p.audioCodec
	if p.transcodeAudio {
		audio = ""
		for i, a := range p.audioArgs {
			if (a == "-c:a" || a == "-acodec" || a == "-codec:a") && i+1 < len(p.audioArgs) {
				audio = p.audioArgs[i+1]
			}
		}
	}
	switch strings.ToLower(audio) {
	case "ac3", "eac3":
		return "AVC_TS_MP_HD_AC3_ISO"
	case "aac", "libfdk_aac":
		return "AVC_TS_MP_HD_AAC_MULT5_ISO"
	case "mp3", "libmp3lame":
		return "AVC_TS_MP_HD_MPEG1_L3_ISO"
	}
	return ""
}

func (p transcodePlan) needed() bool { return p.transcodeVideo || p.transcodeAudio || p.remux }

// planTranscode says whether the video at path needs transcoding for the
// profile: when its renderer doesn't play it (see Profile.Supported), with
// its (first) video stream and its (default, else first) audio stream. It
// is transcoded into MPEG-TS, what the renderer plays in MPEG-TS copied.
func (s *Server) planTranscode(path string, p *Profile) (plan transcodePlan, ok bool) {
	if p == nil || len(p.Supported) == 0 || !p.Transcode.IsEnabled() || s.NoProbe || s.NoTranscode {
		return
	}
	info, err := s.ffmpegProbe(path)
	if err != nil || info == nil {
		return
	}
	plan = transcodePlan{video: -1, audio: -1, burnIn: -1, videoArgs: p.TranscodeVideoArgs(), audioArgs: p.TranscodeAudioArgs()}
	plan.duration, _ = info.Duration()
	if b, err := info.Bitrate(); err == nil {
		plan.bitrate = int64(b)
	}
	var videoCodec, videoProfile string
	var videoLevel int
	// the audio streams, to pick one by the profile's rules
	var audio []mkvpatch.Track
	var audioStreams []map[string]interface{}
	for _, st := range info.Streams {
		index := int(number(st["index"]))
		switch st["codec_type"] {
		case "video":
			if disp, _ := st["disposition"].(map[string]interface{}); number(disp["attached_pic"]) == 1 {
				continue // cover art
			}
			if plan.video >= 0 {
				continue
			}
			plan.video = index
			videoCodec, _ = st["codec_name"].(string)
			videoProfile, _ = st["profile"].(string)
			videoLevel = int(number(st["level"]))
		case "audio":
			disp, _ := st["disposition"].(map[string]interface{})
			tags, _ := st["tags"].(map[string]interface{})
			lang, _ := tags["language"].(string)
			name, _ := tags["title"].(string)
			audio = append(audio, mkvpatch.Track{Type: "audio", Language: lang, Name: name,
				Default: number(disp["default"]) == 1, Original: number(disp["original"]) == 1})
			audioStreams = append(audioStreams, st)
			// the default one, else the first

			if plan.audio >= 0 && (plan.audioDefault || number(disp["default"]) != 1) {
				continue
			}
			plan.audio = index
			plan.audioDefault = number(disp["default"]) == 1
			plan.audioCodec, _ = st["codec_name"].(string)
		}
	}
	// as played without transcoding (see serveMatroska)
	if i := mkvpatch.PreferredAudio(audio, audioRules(p)); i >= 0 {
		st := audioStreams[i]
		plan.audio = int(number(st["index"]))
		plan.audioCodec, _ = st["codec_name"].(string)
	}
	if plan.video < 0 {
		return plan, false
	}
	container, _ := info.Format["format_name"].(string)
	if p.Supports(container, videoCodec, videoProfile, videoLevel, plan.audioCodec) {
		return plan, false
	}
	plan.transcodeVideo = !p.Supports("mpegts", videoCodec, videoProfile, videoLevel, "")
	plan.transcodeAudio = plan.audioCodec != "" && !p.Supports("mpegts", "", "", 0, plan.audioCodec)
	plan.remux = !plan.transcodeVideo && !plan.transcodeAudio
	plan.burnTextSize = p.BurnInTextSize()
	if plan.burnIn, plan.burnText = s.subtitlesToBurnIn(path, info.Streams, p); plan.burnsIn() {
		plan.transcodeVideo, plan.remux = true, false // drawn into it
	}
	return plan, true
}

// number is a JSON number from ffprobe (json.Number, or float64 once through
// the JSON cache); 0 when it isn't one.
func number(v interface{}) float64 {
	f, err := ffprobe.AnyAsFloat64(v)
	if err != nil {
		if s, ok := v.(string); ok {
			f, _ = strconv.ParseFloat(s, 64)
		}
	}
	return f
}

// profileTranscodeArgs are the ffmpeg arguments transcoding as planned into
// MPEG-TS, from start for length (0: to the end): what the renderer doesn't
// play by TranscodeVideo and TranscodeAudio, the rest copied. A muxRate
// (bits per second; 0: none) makes it constant: the video kept under it,
// the rest padded.
func (s *Server) profileTranscodeArgs(path string, plan transcodePlan, start, length time.Duration, muxRate int64) []string {
	args := []string{"ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error"}
	burnIn := plan.burnsIn()
	var textFilter string
	if plan.burnText != nil {
		var err error
		if textFilter, err = s.subtitlesFilter(*plan.burnText, plan.burnTextSize); err != nil {
			s.Logger.Error("subtitles not burnt in", "path", path, "error", err)
		}
	}
	if burnIn {
		// the file's times throughout: the subtitles are read from
		// earlier than the video (below), and overlaid by time
		args = append(args, "-copyts")
	}
	if start > 0 {
		args = append(args, "-ss", misc.FormatDurationSexagesimal(start))
	}
	args = append(args, "-i", path)
	if plan.burnIn >= 0 {
		// the subtitles from a while before: one shown at the start began
		// before it, and a seek skips it
		args = append(args, "-ss", misc.FormatDurationSexagesimal(max(start-burnInLead, 0)), "-i", path)
	}
	if length > 0 {
		if burnIn { // the file's times: to the end time
			args = append(args, "-to", misc.FormatDurationSexagesimal(start+length))
		} else {
			args = append(args, "-t", misc.FormatDurationSexagesimal(length))
		}
	}
	switch {
	case plan.burnIn >= 0:
		// the subtitle pictures over the video, scaled to it
		args = append(args, "-filter_complex", fmt.Sprintf(
			"[1:%d][0:%d]scale2ref[sub][v];[v][sub]overlay=eof_action=pass[out]", plan.burnIn, plan.video),
			"-map", "[out]")
	case textFilter != "":
		// the text drawn by libass, by the file's times (-copyts)
		args = append(args, "-filter_complex", fmt.Sprintf("[0:%d]%s[out]", plan.video, textFilter), "-map", "[out]")
	default:
		args = append(args, "-map", fmt.Sprintf("0:%d", plan.video))
	}
	if plan.audio >= 0 {
		args = append(args, "-map", fmt.Sprintf("0:%d", plan.audio))
	}
	if plan.transcodeVideo {
		args = append(args, plan.videoArgs...)
		if muxRate > 0 {
			// later options win: under the mux rate, with room for audio
			// and the container
			v := muxRate * 3 / 4
			args = append(args, "-maxrate", strconv.FormatInt(v, 10), "-bufsize", strconv.FormatInt(v, 10))
		}
	} else {
		args = append(args, "-c:v", "copy")
	}
	if plan.transcodeAudio {
		args = append(args, plan.audioArgs...)
	} else {
		args = append(args, "-c:a", "copy")
	}
	if start > 0 && !burnIn {
		// the times of the file, not from 0 at each seek
		args = append(args, "-output_ts_offset", strconv.FormatFloat(start.Seconds(), 'f', 3, 64))
	}
	args = append(args, "-f", "mpegts")
	if muxRate > 0 {
		// no mux delay: the time at byte b is exactly b / rate, which
		// renderers seeking by bytes look for
		args = append(args, "-muxrate", strconv.FormatInt(muxRate, 10), "-muxdelay", "0", "-muxpreload", "0")
	}
	return append(args, "pipe:")
}

// profileTranscodeSpec transcodes as planned, seeking by time.
func (s *Server) profileTranscodeSpec(plan transcodePlan) transcodeSpec {
	return transcodeSpec{
		exactTimeSeekRange: true,
		mimeType:           "video/mpeg",
		DLNAProfileName:    plan.dlnaProfileName(),
		Transcode: func(path string, start, length time.Duration, stderr io.Writer) (io.ReadCloser, error) {
			return transcode.Pipe(s.profileTranscodeArgs(path, plan, start, length, 0), stderr)
		},
	}
}

// setTimeSeekRange answers a time seek with the range and the duration, as
// Jellyfin and UMS do: "npt=<start>-<end>/<duration>" in seconds, and
// X-AvailableSeekRange; not canonicalized, as they write them.
func setTimeSeekRange(w http.ResponseWriter, r dlna.NPTRange, duration time.Duration) {
	end := r.End
	if end <= 0 || end > duration {
		end = duration
	}
	h := w.Header()
	delete(h, http.CanonicalHeaderKey(dlna.TimeSeekRangeDomain))
	h["TimeSeekRange.dlna.org"] = []string{fmt.Sprintf("npt=%.3f-%.3f/%.3f", r.Start.Seconds(), end.Seconds(), duration.Seconds())}
	h["X-AvailableSeekRange"] = []string{fmt.Sprintf("1 npt=0.000-%.3f", duration.Seconds())}
}
