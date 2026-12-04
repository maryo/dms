package dms

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/ffprobe"

	"github.com/anacrolix/dms/dlna"
	"github.com/anacrolix/dms/misc"
	"github.com/anacrolix/dms/transcode"
	"github.com/anacrolix/dms/upnpav"
)

// VideoFormat is a kind of video a renderer plays: a codec (ffprobe's
// codec_name, e.g. "h264", "hevc"), optionally only some of its profiles
// (ffprobe's profile, e.g. "Main 10") up to a level (ffprobe's level: for
// HEVC 30 times the level, 93 is 3.1; for H.264 10 times, 41 is 4.1).
type VideoFormat struct {
	Codec    string
	Profiles []string `json:",omitempty"`
	MaxLevel int      `json:",omitempty"`
}

func (f VideoFormat) plays(codec, profile string, level int) bool {
	if !strings.EqualFold(f.Codec, codec) {
		return false
	}
	if len(f.Profiles) > 0 && !slices.ContainsFunc(f.Profiles, func(p string) bool { return strings.EqualFold(p, profile) }) {
		return false
	}
	return f.MaxLevel <= 0 || level <= f.MaxLevel
}

// Default ffmpeg arguments for what a renderer doesn't play: H.264 as good
// as the original looks (the CRF sets the quality, the preset mostly the
// size), and AC3, which keeps 5.1.
var (
	DefaultTranscodeVideoArgs = []string{"-c:v", "libx264", "-preset", "medium", "-crf", "18",
		"-pix_fmt", "yuv420p", "-profile:v", "high", "-level:v", "4.1", "-maxrate", "40M", "-bufsize", "80M"}
	DefaultTranscodeAudioArgs = []string{"-c:a", "ac3", "-b:a", "640k"}
)

// profileTranscode is the transcode= of res URLs transcoding for the
// renderer's profile.
const profileTranscode = "profile"

// profileTranscodeResource is the res of the transcode for the profile,
// the only one: renderers take what they like of those listed. It seeks by
// time, or by bytes for profiles with Transcode SeekByBytes (then size and
// rate are its exact size and constant rate).
func profileTranscodeResource(host string, query url.Values, p *Profile, plan transcodePlan, resolution, duration string, size, rate int64) upnpav.Resource {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("transcode", profileTranscode)
	bytes := p.seeksByBytes()
	res := upnpav.Resource{
		ProtocolInfo: "http-get:*:" + plan.mimeType() + ":" + dlna.ContentFeatures{
			ProfileName:     plan.dlnaProfileName(),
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
	// Into the container, though nothing is transcoded: the renderer
	// doesn't take the file's.
	remux bool
	// ffprobe's name of what it is made into: "mpegts" or "matroska".
	container string
	// The profile it is planned for, and the video's path in Server.FS.
	profile              *Profile
	path                 string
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

// matroska says whether it is made into Matroska.
func (plan transcodePlan) matroska() bool { return plan.container == "matroska" }

// mimeType is the MIME type of what is made.
func (plan transcodePlan) mimeType() string {
	if plan.matroska() {
		return "video/x-matroska"
	}
	return "video/mpeg"
}

// burnsIn says whether subtitles are burnt into the video.
func (plan transcodePlan) burnsIn() bool {
	return plan.burnIn >= 0 || plan.burnText != nil
}

// dlnaProfileName is the DLNA profile of the MPEG-TS made, by its audio:
// renderers (older Samsung TVs) skip a transcode without one. The names
// are Jellyfin's for H.264 in MPEG-TS.
func (p transcodePlan) dlnaProfileName() string {
	if p.matroska() {
		return "" // DLNA has none for Matroska
	}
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

// enabled says whether the profile's renderer is given transcodes.
func (t TranscodeSettings) enabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// transcodeContainer is ffprobe's name of what the profile's transcodes are
// made into: Matroska, with all the video's subtitles, when the renderer
// plays it (see Supported) and seeks by time (a Matroska file's size isn't
// known before it is made); else MPEG-TS, which DLNA renderers play.
func (p *Profile) transcodeContainer() string {
	if !p.seeksByBytes() && slices.ContainsFunc(p.Supported, func(f SupportedFormat) bool { return f.inContainers("matroska") }) {
		return "matroska"
	}
	return "mpegts"
}

// planTranscode says whether the video at path needs transcoding for the
// profile: when its renderer doesn't play it (see Profile.Supported), with
// its (first) video stream and its (default, else first) audio stream. It
// is transcoded into MPEG-TS (or Matroska), what the renderer plays in it
// copied.
func (s *Server) planTranscode(path string, p *Profile) (plan transcodePlan, ok bool) {
	if p == nil || len(p.Supported) == 0 || !p.Transcode.enabled() || s.NoProbe || s.NoTranscode {
		return
	}
	info, err := s.ffmpegProbe(path)
	if err != nil || info == nil {
		return
	}
	plan = transcodePlan{video: -1, audio: -1, burnIn: -1, videoArgs: p.transcodeVideoArgs(), audioArgs: p.transcodeAudioArgs()}
	plan.duration, _ = info.Duration()
	if b, err := info.Bitrate(); err == nil {
		plan.bitrate = int64(b)
	}
	var videoCodec, videoProfile string
	var videoLevel int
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
			// the default one, else the first
			disp, _ := st["disposition"].(map[string]interface{})
			if plan.audio >= 0 && (plan.audioDefault || number(disp["default"]) != 1) {
				continue
			}
			plan.audio = index
			plan.audioDefault = number(disp["default"]) == 1
			plan.audioCodec, _ = st["codec_name"].(string)
		}
	}
	if plan.video < 0 {
		return plan, false
	}
	container, _ := info.Format["format_name"].(string)
	if p.supports(container, videoCodec, videoProfile, videoLevel, plan.audioCodec) {
		return plan, false
	}
	plan.container, plan.profile, plan.path = p.transcodeContainer(), p, path
	plan.transcodeVideo = !p.supports(plan.container, videoCodec, videoProfile, videoLevel, "")
	plan.transcodeAudio = plan.audioCodec != "" && !p.supports(plan.container, "", "", 0, plan.audioCodec)
	plan.remux = !plan.transcodeVideo && !plan.transcodeAudio
	plan.burnTextSize = p.burnInTextSize()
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
	// Matroska: the subtitle files next to the video too (as UTF-8 files
	// made once), and all embedded ones
	var subs []matroskaSubtitle
	if plan.matroska() && !burnIn {
		subs = s.matroskaSubtitles(plan)
		for _, sub := range subs {
			if sub.file != "" {
				if start > 0 {
					args = append(args, "-ss", misc.FormatDurationSexagesimal(start))
				}
				args = append(args, "-i", sub.file)
			}
		}
	}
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
	args = append(args, matroskaSubtitleArgs(subs)...)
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
	if plan.matroska() {
		return append(args, "-f", "matroska", "pipe:")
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
		mimeType:           plan.mimeType(),
		DLNAProfileName:    plan.dlnaProfileName(),
		Transcode: func(path string, start, length time.Duration, stderr io.Writer) (io.ReadCloser, error) {
			return transcode.Pipe(s.profileTranscodeArgs(path, plan, start, length, 0), stderr)
		},
	}
}

func (p *Profile) transcodeVideoArgs() []string {
	if len(p.Transcode.VideoArgs) > 0 {
		return p.Transcode.VideoArgs
	}
	return DefaultTranscodeVideoArgs
}

func (p *Profile) transcodeAudioArgs() []string {
	if len(p.Transcode.AudioArgs) > 0 {
		return p.Transcode.AudioArgs
	}
	return DefaultTranscodeAudioArgs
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
