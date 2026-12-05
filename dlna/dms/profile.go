package dms

import (
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/anacrolix/dms/dlna/dms/profiles"
)

// profileFor is the Profile of the device making the request (see
// LoadProfiles).
func (s *Server) profileFor(r *http.Request) *Profile {
	ps := s.profiles()
	client, _, _ := net.SplitHostPort(r.RemoteAddr)
	var devices []DeviceDescription
	if s.renderers != nil {
		devices = s.renderers.devices(client)
	}
	p, ties := ps.ForDevice(r.UserAgent(), client, devices)
	s.KnownDevices.connected(client, r.UserAgent(), devices, p.Name)
	if prev, ok := s.clientProfiles.Swap(client, p.Name); !ok || prev != p.Name {
		attrs := []any{"client", client, "user_agent", r.UserAgent(), "profiles", p.Name}
		var models []string // a device may have several descriptions
		for _, d := range devices {
			if d.ModelName != "" && !slices.Contains(models, d.ModelName) {
				models = append(models, d.ModelName)
			}
		}
		if len(models) > 0 {
			attrs = append(attrs, "model_name", strings.Join(models, ", "))
		}
		s.Logger.Info("profiles", attrs...)
		if len(ties) > 0 {
			s.Logger.Warn("profiles matching alike, of the same Priority: the first applied", "client", client, "profiles", strings.Join(ties, ", "))
		}
	}
	return p
}

var noProfiles = profiles.None()

func (s *Server) profiles() *Profiles {
	if s.Profiles == nil {
		return noProfiles
	}
	return s.Profiles
}

// mimeTypeFor is the MIME type to give the profile's renderer for the
// audio or video file: as the first of its Supported formats in the file's
// container with a MimeType says, else the usual one.
func (s *Server) mimeTypeFor(p *Profile, path string, t mimeType) string {
	if !(t.IsVideo() || t.IsAudio()) || s.NoProbe ||
		!slices.ContainsFunc(p.Supported, func(f SupportedFormat) bool { return f.MimeType != "" }) {
		return string(t)
	}
	info, err := s.ffmpegProbe(path)
	if err != nil || info == nil {
		return string(t)
	}
	container, _ := info.Format["format_name"].(string)
	for _, f := range p.Supported {
		if f.MimeType != "" && f.InContainers(container) {
			return f.MimeType
		}
	}
	return string(t)
}

// profileByName is the Profile named in a URL (see profileFor), the one
// for all (without selectors) for none or one unknown.
func (s *Server) profileByName(name string) *Profile {
	ps := s.profiles()
	if p := ps.ByNames(name); p != nil {
		return p
	}
	return ps.Default
}
