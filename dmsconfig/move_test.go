package dmsconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveConfig(t *testing.T) {
	root := t.TempDir()
	home, app, fixed := filepath.Join(root, "home"), filepath.Join(root, "app"), filepath.Join(root, "data")
	write := func(name, s string) {
		os.MkdirAll(filepath.Dir(name), 0o755)
		if err := os.WriteFile(name, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			return "<none>"
		}
		return string(b)
	}
	// data beside the config: it goes along; what was there set aside
	write(filepath.Join(home, "config.json"), `{"DataPath": "."}`)
	write(filepath.Join(home, "devices.json"), "devices")
	write(filepath.Join(home, "bookmarks.json"), "bookmarks")
	write(filepath.Join(app, "devices.json"), "older")
	if err := MoveConfig(filepath.Join(home, "config.json"), filepath.Join(app, "config.json"), false); err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(app, "config.json")) != `{"DataPath": "."}` || read(filepath.Join(app, "devices.json")) != "devices" ||
		read(filepath.Join(app, "bookmarks.json")) != "bookmarks" || read(filepath.Join(app, "devices.json.bck")) != "older" {
		t.Error("not moved with its data")
	}
	if read(filepath.Join(home, "config.json")) == "<none>" || read(filepath.Join(home, "devices.json")) != "devices" {
		t.Error("the old ones not kept")
	}
	// back, retired: the config there before set aside, this one too
	if err := MoveConfig(filepath.Join(app, "config.json"), filepath.Join(home, "config.json"), true); err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(app, "config.json")) != "<none>" || read(filepath.Join(app, "config.json.bck")) == "<none>" ||
		read(filepath.Join(home, "config.json.bck")) == "<none>" || read(filepath.Join(home, "config.json")) == "<none>" {
		t.Error("not retired")
	}
	// data at a fixed place: stays
	write(filepath.Join(home, "config.json"), `{"DataPath": "`+filepath.ToSlash(fixed)+`"}`)
	write(filepath.Join(fixed, "devices.json"), "fixed")
	if err := MoveConfig(filepath.Join(home, "config.json"), filepath.Join(root, "other", "config.json"), false); err != nil {
		t.Fatal(err)
	}
	if read(filepath.Join(root, "other", "devices.json")) != "<none>" || read(filepath.Join(fixed, "devices.json")) != "fixed" {
		t.Error("fixed data moved")
	}
	// no config: nothing
	if err := MoveConfig(filepath.Join(root, "none.json"), filepath.Join(root, "x", "config.json"), true); err != nil {
		t.Error(err)
	}
	if read(filepath.Join(root, "x", "config.json")) != "<none>" {
		t.Error("made one")
	}
}
