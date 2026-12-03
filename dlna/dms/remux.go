package dms

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/anacrolix/dms/remux"
)

// Profile is what a kind of renderer can take, found by its User-Agent.
type Profile struct {
	Name string
	// Matches when the User-Agent of its browse requests contains this.
	UserAgent string
	// The most tracks in one file; files with more are served as a copy
	// with fewer subtitles (see Server.Remux). 0 for no limit.
	MaxTracks int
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

// remuxFor says whether the file at path (as served) needs a copy for the
// profile, and the copy's name and plan.
func (s *Server) remuxFor(path string, p *Profile) (name string, plan remux.Plan, needed bool) {
	if s.Remux == nil || p == nil || p.MaxTracks <= 0 || s.NoProbe {
		return
	}
	fi, err := fs.Stat(s.FS, path)
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	info, err := s.ffmpegProbe(path)
	if err != nil || info == nil {
		return
	}
	rules := remux.Rules{MaxTracks: p.MaxTracks, PreferredSubtitleLanguages: s.PreferredSubtitleLanguages}
	plan, needed = remux.MakePlan(remux.StreamsFromProbe(info.Streams), rules)
	if needed {
		name = remux.Name(path, fi.Size(), fi.ModTime(), rules)
	}
	return
}

// serveRemuxed serves the copy of the file for the profile named in the
// request if the file needs one and it is made; if it is not made yet, it
// is queued first and false is returned: the original is served meanwhile.
func (s *Server) serveRemuxed(w http.ResponseWriter, r *http.Request, path string) bool {
	p := s.profileByName(r.URL.Query().Get("profile"))
	name, plan, needed := s.remuxFor(path, p)
	if !needed {
		return false
	}
	copyPath, ok := s.Remux.Use(name)
	if !ok {
		s.Remux.Want(name, s.realFilePath(path), plan, true)
		return false
	}
	http.ServeFile(w, r, copyPath)
	return true
}
