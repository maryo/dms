package dlna

import (
	"testing"
	"time"
)

func TestContentFeaturesString(t *testing.T) {
	a := ContentFeatures{
		Transcoded:      true,
		SupportTimeSeek: true,
	}.String()
	e := "DLNA.ORG_OP=10;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=01700000000000000000000000000000"
	if e != a {
		t.Fatal(a)
	}
}

func TestParseNPTTimeSeconds(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"12":           12 * time.Second,
		"12.5":         12500 * time.Millisecond,
		"00:10:00.000": 10 * time.Minute,
		"1:02:03":      time.Hour + 2*time.Minute + 3*time.Second,
	} {
		if got, err := ParseNPTTime(s); err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", s, got, err, want)
		}
	}
	if _, err := ParseNPTTime("x"); err == nil {
		t.Error("x: error")
	}
}
