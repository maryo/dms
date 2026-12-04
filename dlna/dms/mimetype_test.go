package dms

import "testing"

func TestMimeTypeByBaseName(t *testing.T) {
	for name, want := range map[string]mimeType{
		"a.ts":      "video/mpeg", // as DLNA gives MPEG-TS
		"a.ts.part": "video/mpeg",
	} {
		if got := mimeTypeByBaseName(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}
