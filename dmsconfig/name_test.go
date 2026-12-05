package dmsconfig

import (
	"testing"

	"github.com/anacrolix/dms/dlna/dms"
)

func TestDefaultFriendlyName(t *testing.T) {
	if got, want := DefaultFriendlyName(), dms.DefaultFriendlyName(); got != want {
		t.Errorf("%q, the server's %q", got, want)
	}
}
