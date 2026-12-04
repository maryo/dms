package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigWithComments(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{
	// the name shown on renderers
	"FriendlyName": "test", /* inline */
	"NoTranscode": true, // trailing comma next
}
`), 0o644)
	var c dmsConfig
	c.load(p)
	if c.FriendlyName != "test" || !c.NoTranscode {
		t.Errorf("%+v", c)
	}
}
