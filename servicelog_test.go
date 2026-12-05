package main

import (
	"strings"
	"testing"
)

func TestLastLines(t *testing.T) {
	log := []byte("a\nb\nc\n")
	if got := string(lastLines(log, 2)); got != "b\nc\n" {
		t.Errorf("last lines: %q", got)
	}
	if got := string(lastLines(log, 5)); !strings.HasPrefix(got, "a\n") {
		t.Errorf("all lines: %q", got)
	}
}
