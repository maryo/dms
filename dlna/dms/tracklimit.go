package dms

import (
	"io"
	"net/http"
	"strings"

	"github.com/anacrolix/dms/tracklimit"
)

// Profile is what a kind of renderer can take, found by its User-Agent.
type Profile struct {
	Name string
	// Matches when the User-Agent of its browse requests contains this.
	UserAgent string
	// The most tracks in one Matroska file; files with more are served
	// with fewer subtitle tracks (see package tracklimit). 0 for no limit.
	MaxTracks int
	// Subtitle files without markup (<i>, <font ...>, {\an8}): for
	// renderers that show it as text, or show none of it anyway.
	PlainSubtitles bool
	// The character set subtitle files are sent in (e.g. "windows-1250"),
	// for renderers that don't take UTF-8; UTF-8 when empty.
	SubtitleCharset string
	// Whether to transcode what it doesn't play (see Video, Audio): set,
	// it overrides the server's Transcode.
	Transcode *bool `json:",omitempty"`
	// MIME types to give for others, e.g. {"video/mp2t": "video/mpeg"}:
	// an older Samsung TV won't play MPEG-TS files offered as video/mp2t,
	// which isn't among the types it takes.
	MimeTypes map[string]string `json:",omitempty"`
	// Subtitles burnt into its transcodes, always shown then: "none" (the
	// default) or "image": image subtitles (Blu-ray's PGS, DVD's VobSub),
	// which can't be given as subtitle files, in the most wanted language,
	// when no text subtitles are in a language as wanted.
	TranscodeBurnInSubtitles string `json:",omitempty"`
	// How its transcodes seek: "time" (the default: DLNA time seeks,
	// TimeSeekRange) or "bytes", for renderers that seek only by bytes:
	// MPEG-TS at a constant rate, so that its size and the time at each
	// byte are exact (the padding is sent too).
	TranscodeSeek string `json:",omitempty"`
	// The constant rate of byte-seeking transcodes, Mb/s: fixed, or else
	// so that the video, capped at the source's bitrate times the factor,
	// gets three quarters of it, within the minimum and the maximum (the
	// Default... values when 0).
	TranscodeMuxRateMbps     float64 `json:",omitempty"`
	TranscodeVideoRateFactor float64 `json:",omitempty"`
	TranscodeMuxRateMinMbps  float64 `json:",omitempty"`
	TranscodeMuxRateMaxMbps  float64 `json:",omitempty"`
	// The video it plays; others are transcoded (TranscodeVideo) when
	// transcoding. Empty: all.
	Video []VideoFormat
	// The audio codecs it plays (ffprobe's codec_name); others are
	// transcoded (TranscodeAudio) when transcoding, the video copied if it
	// plays it. Empty: all.
	Audio []string
}

// profileForUserAgent is the first profile matching, nil for none.
func (s *Server) profileForUserAgent(userAgent string) *Profile {
	for i := range s.Profiles {
		p := &s.Profiles[i]
		if p.UserAgent != "" && strings.Contains(userAgent, p.UserAgent) {
			return p
		}
	}
	return nil
}

func (s *Server) profileByName(name string) *Profile {
	if name == "" {
		return nil
	}
	for i := range s.Profiles {
		if s.Profiles[i].Name == name {
			return &s.Profiles[i]
		}
	}
	return nil
}

// serveTrackLimited serves the Matroska file with fewer tracks if the
// profile named in the request takes fewer than it has; false if it served
// nothing (the file is to be served as it is).
func (s *Server) serveTrackLimited(w http.ResponseWriter, r *http.Request, path string) bool {
	p := s.profileByName(r.URL.Query().Get("profile"))
	if p == nil || p.MaxTracks <= 0 {
		return false
	}
	f, err := s.FS.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	rules := tracklimit.Rules{MaxTracks: p.MaxTracks, PreferredSubtitleLanguages: s.PreferredSubtitleLanguages}
	patched, ok, err := tracklimit.Patched(rs, rules)
	if err != nil {
		s.Logger.Info("track limit: serving the file as it is", "path", path, "error", err)
		return false
	}
	if !ok {
		return false
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), patched)
	return true
}

// mimeType is the MIME type to give the profile's renderer for a file of
// the type: as the profile's MimeTypes say, else as it is.
func (p *Profile) mimeType(t mimeType) string {
	if p != nil {
		if m, ok := p.MimeTypes[string(t)]; ok && m != "" {
			return m
		}
	}
	return string(t)
}
