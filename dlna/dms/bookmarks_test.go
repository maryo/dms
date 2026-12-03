package dms

import (
	"path/filepath"
	"testing"
)

func TestBookmarks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "bookmarks.json")
	b, err := LoadBookmarks(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Set("Show/e1.mkv", 482); err != nil {
		t.Fatal(err)
	}
	b.Set("Show/e2.mkv", 10) // too early to keep
	again, err := LoadBookmarks(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get("Show/e1.mkv"); got != 482 {
		t.Errorf("after loading: %d, want 482", got)
	}
	if got := again.Get("Show/e2.mkv"); got != 0 {
		t.Errorf("under 30 s: %d, want none", got)
	}
	again.Set("Show/e1.mkv", 0) // played to the end
	if got := again.Get("Show/e1.mkv"); got != 0 {
		t.Errorf("cleared: %d", got)
	}
	var none *Bookmarks
	if none.Get("x") != 0 {
		t.Error("no bookmarks kept: 0")
	}
}
