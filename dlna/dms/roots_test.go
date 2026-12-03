package dms

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestRootsFS(t *testing.T) {
	base := t.TempDir()
	for _, f := range []string{"tv/Show/e1.mkv", "films/Film.mkv"} {
		p := filepath.Join(base, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	r, err := newRootsFS([]Root{{Label: "Seriály", Path: filepath.Join(base, "tv")}, {Path: filepath.Join(base, "films")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(r, "Seriály/Show/e1.mkv", "films/Film.mkv"); err != nil {
		t.Error(err)
	}
	entries, err := fs.ReadDir(r, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"Seriály", "films"}; !reflect.DeepEqual(names, want) {
		t.Errorf("top level %v, want %v (in the order given)", names, want)
	}
	if p, _ := r.realPath("Seriály/Show/e1.mkv"); p != filepath.Join(base, "tv", "Show", "e1.mkv") {
		t.Errorf("real path %s", p)
	}
	if _, err := r.Open("other/x"); err == nil {
		t.Error("an unknown folder: error")
	}
	if _, err := newRootsFS([]Root{{Path: "/a/x"}, {Path: "/b/x"}}); err == nil {
		t.Error("two folders named x: error")
	}
}
