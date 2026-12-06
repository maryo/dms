package dms

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBookmarks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "bookmarks.json")
	b, err := LoadBookmarks(p, DefaultBookmarkMinSeconds)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Set("uuid:tv1", "Show/e1.mkv", 482); err != nil {
		t.Fatal(err)
	}
	b.Set("uuid:tv2", "Show/e1.mkv", 100)
	b.Set("uuid:tv1", "Show/e2.mkv", 10) // too early to keep
	b.remember("192.168.1.13", "uuid:tv1", "[TV]Samsung")
	again, err := LoadBookmarks(p, DefaultBookmarkMinSeconds)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get("uuid:tv1", "Show/e1.mkv"); got != 482 {
		t.Errorf("after loading: %d, want 482", got)
	}
	if got := again.Get("uuid:tv2", "Show/e1.mkv"); got != 100 {
		t.Errorf("the other renderer's: %d, want 100", got)
	}
	if got := again.Get("uuid:tv1", "Show/e2.mkv"); got != 0 {
		t.Errorf("under 30 s: %d, want none", got)
	}
	if got := again.Get("", "Show/e1.mkv"); got != 0 {
		t.Errorf("unknown renderer: %d, want none", got)
	}
	if got := again.device("192.168.1.13"); got != "uuid:tv1" {
		t.Errorf("renderer at the address: %q", got)
	}
	again.Set("uuid:tv1", "Show/e1.mkv", 0) // played to the end
	if got := again.Get("uuid:tv1", "Show/e1.mkv"); got != 0 {
		t.Errorf("cleared: %d", got)
	}
	var none *Bookmarks
	if none.Get("uuid:tv1", "x") != 0 {
		t.Error("no bookmarks kept: 0")
	}
	old := filepath.Join(t.TempDir(), "old.json")
	os.WriteFile(old, []byte(`{"Show/e1.mkv": 482}`), 0o644)
	if _, err := LoadBookmarks(old, 30); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("the old format: %v", err)
	}
}

func TestDeviceID(t *testing.T) {
	b, _ := LoadBookmarks(filepath.Join(t.TempDir(), "b.json"), 30)
	s := &Server{Bookmarks: b, renderers: newRenderers(testLogger())}
	s.renderers.byIP["192.168.1.13"] = map[string]*deviceEntry{
		"http://192.168.1.13:7676/a": {desc: DeviceDescription{UDN: "uuid:aaa", DeviceType: "urn:samsung.com:device:RemoteControlReceiver:1"}, fetched: now(), seen: now()},
		"http://192.168.1.13:7676/b": {desc: DeviceDescription{UDN: "uuid:tv", DeviceType: "urn:schemas-upnp-org:device:MediaRenderer:1", FriendlyName: "TV"}, fetched: now(), seen: now()},
	}
	req := func(ip string) string {
		r := httptest.NewRequest("POST", "/ctl", nil)
		r.RemoteAddr = ip + ":1"
		return s.deviceID(r)
	}
	if got := req("192.168.1.13"); got != "uuid:tv" {
		t.Errorf("the MediaRenderer's: %q", got)
	}
	// dms started again: the description not read yet
	s.renderers = newRenderers(testLogger())
	s.renderers.searched["192.168.1.13"] = now() // no search
	if got := req("192.168.1.13"); got != "uuid:tv" {
		t.Errorf("remembered by the address: %q", got)
	}
	s.renderers.searched["192.168.1.14"] = now()
	if got := req("192.168.1.14"); got != "" {
		t.Errorf("unknown: %q", got)
	}
}

func TestBookmarksByFilePath(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "bookmarks.json")
	// As an older dms kept them, serving the TV Shows folder alone.
	os.WriteFile(p, []byte(`{"Devices": {"tv": {
		"Positions": {"Fargo/01.mkv": 97},
		"LastPlayed": {".": "Fargo", "Fargo": "Fargo/01.mkv"}
	}}}`), 0o644)
	tvShows := filepath.Join(dir, "TV Shows")
	b, err := LoadBookmarks(p, DefaultBookmarkMinSeconds)
	if err != nil {
		t.Fatal(err)
	}
	b.useFilePaths(func(objectPath string) string {
		return filepath.Join(tvShows, filepath.FromSlash(safeFilePath(objectPath)))
	})
	if got := b.Get("tv", "Fargo/01.mkv"); got != 97 {
		t.Errorf("moved over: %d, want 97", got)
	}
	if data, _ := os.ReadFile(p); strings.Contains(string(data), `"Fargo/01.mkv"`) {
		t.Errorf("not saved by file path: %s", data)
	}
	// Then serving more folders, TV Shows as a top level folder.
	again, err := LoadBookmarks(p, DefaultBookmarkMinSeconds)
	if err != nil {
		t.Fatal(err)
	}
	again.useFilePaths(func(objectPath string) string {
		rest, ok := strings.CutPrefix(safeFilePath(objectPath), "TV Shows")
		if !ok {
			return ""
		}
		return filepath.Join(tvShows, filepath.FromSlash(rest))
	})
	if got := again.Get("tv", "TV Shows/Fargo/01.mkv"); got != 97 {
		t.Errorf("with the folders set differently: %d, want 97", got)
	}
	if !again.lastPlayed("tv", "TV Shows/Fargo/01.mkv") || !again.lastPlayed("tv", "TV Shows/Fargo") {
		t.Error("last played not kept")
	}
	again.Set("tv", "TV Shows/Fargo/02.mkv", 300)
	if got := again.Get("tv", "TV Shows/Fargo/02.mkv"); got != 300 {
		t.Errorf("a new one: %d, want 300", got)
	}
}
