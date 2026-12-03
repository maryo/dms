package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anacrolix/dms/rrcache"
)

// Saving over an existing cache file replaces it, on Windows too, and
// leaves no temporary files behind.
func TestFFprobeCacheSaveReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ffprobe-cache")
	cache := &fFprobeCache{c: rrcache.New(1 << 20)}
	for i := 0; i < 2; i++ {
		if err := cache.save(path); err != nil {
			t.Fatalf("save %d: %v", i+1, err)
		}
	}
	if err := (&fFprobeCache{c: rrcache.New(1 << 20)}).load(path); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("files left: %v", names)
	}
}
