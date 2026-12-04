package dms

import "testing"

func TestProfileMimeType(t *testing.T) {
	p := &Profile{MimeTypes: map[string]string{"video/mp2t": "video/mpeg"}}
	if got := p.mimeType("video/mp2t"); got != "video/mpeg" {
		t.Errorf("mapped: %s", got)
	}
	if got := p.mimeType("video/x-matroska"); got != "video/x-matroska" {
		t.Errorf("not mapped: %s", got)
	}
	var none *Profile
	if got := none.mimeType("video/mp2t"); got != "video/mp2t" {
		t.Errorf("no profile: %s", got)
	}
}
