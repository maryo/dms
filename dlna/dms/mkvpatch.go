package dms

import (
	"io"
	"net/http"
	"reflect"

	"github.com/anacrolix/dms/mkvpatch"
)

// serveMatroska serves the Matroska file changed for the profile named in
// the request: with fewer tracks if it takes fewer than the file has, its
// audio and subtitle tracks in the order preferred, its text subtitles
// without markup if it wants them plain, with its line break. False if it
// served nothing (the file is to be served as it is).
func (s *Server) serveMatroska(w http.ResponseWriter, r *http.Request, path string) bool {
	p := s.profileByName(r.URL.Query().Get("profile"))
	rules := audioRules(p)
	rules.MaxTracks = p.MaxTracks
	rules.PreferredSubtitleLanguages = p.PreferredSubtitleLanguages
	if reflect.ValueOf(rules).IsZero() && !p.PlainSubtitles && p.LineBreak() == nil {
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
	patched, ok, err := mkvpatch.Open(rs, mkvpatch.Options{
		Rules:     rules,
		PlainText: p.PlainSubtitles,
		LineBreak: p.LineBreak(),
	})
	if err != nil {
		s.Logger.Info("matroska: serving the file as it is", "path", path, "error", err)
		return false
	}
	if !ok {
		return false
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), patched)
	return true
}

// audioRules are the profile's rules for the audio played.
func audioRules(p *Profile) mkvpatch.Rules {
	return mkvpatch.Rules{
		PreferOriginalAudio:     p.PreferOriginalAudio,
		PreferredAudioLanguages: p.PreferredAudioLanguages,
		AvoidedAudioLanguages:   p.AvoidedAudioLanguages,
	}
}
