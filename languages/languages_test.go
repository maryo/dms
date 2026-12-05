package languages

import "testing"

func TestCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"cs": "ces", "cze": "ces", "ces": "ces", "cs-CZ": "ces", "CZE": "ces",
		"vi": "vie", "sw": "swa", "gre": "ell", "nb": "nob", "xyz": "xyz",
	} {
		if got := Canonical(in); got != want {
			t.Errorf("Canonical(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"czech": "ces", "Greek": "ell", "sw": "swa", "und": "und"} {
		if got, ok := FromTag(in); !ok || got != want {
			t.Errorf("FromTag(%q) = %q, %v", in, got, ok)
		}
	}
	if _, ok := FromTag("forced"); ok {
		t.Error("forced is no language")
	}
}
