package dms

import (
	"path/filepath"
	"testing"
)

func TestMarkTitle(t *testing.T) {
	for in, want := range map[string]string{
		"03 - The War.mkv":         "03 (▶) The War.mkv",
		"03. The War.mkv":          "03 (▶) The War.mkv",
		"S01E03 - The War.mkv":     "S01E03 (▶) The War.mkv",
		"S01E03 The War.mkv":       "S01E03 (▶) The War.mkv",
		"S01E03.The.War.1080p.mkv": "S01E03 (▶) The.War.1080p.mkv",
		"S01E03The War.mkv":        "S01E03 (▶) The War.mkv",
		"1x03 - The War.mkv":       "1x03 (▶) The War.mkv",
		"03":                       "03 (▶)",
		"Season 1":                 "(▶) Season 1",
		"1923":                     "(▶) 1923",
		"3D Movie.mkv":             "(▶) 3D Movie.mkv",
		"Movie.mkv":                "(▶) Movie.mkv",
	} {
		if got := markTitle(in); got != want {
			t.Errorf("markTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLastPlayed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bookmarks.json")
	b, err := LoadBookmarks(p, DefaultBookmarkMinSeconds)
	if err != nil {
		t.Fatal(err)
	}
	b.played("tv", "TV Shows/1923/Season 1/03.mkv")
	b.played("tv", "TV Shows/Fargo/Season 4/01.mkv")
	for path, want := range map[string]bool{
		"TV Shows":                      true,
		"TV Shows/Fargo":                true,
		"TV Shows/1923":                 false, // Fargo played since
		"TV Shows/1923/Season 1":        true,  // still the last in 1923
		"TV Shows/1923/Season 1/03.mkv": true,
		"TV Shows/1923/Season 1/04.mkv": false,
	} {
		if got := b.lastPlayed("tv", path); got != want {
			t.Errorf("lastPlayed(%q) = %v", path, got)
		}
	}
	if b.lastPlayed("other", "TV Shows") {
		t.Error("another renderer's")
	}
	again, err := LoadBookmarks(p, DefaultBookmarkMinSeconds)
	if err != nil || !again.lastPlayed("tv", "TV Shows/Fargo/Season 4/01.mkv") {
		t.Errorf("not kept: %v", err)
	}
}
