package dmsconfig

import (
	"os"
)

// DefaultFriendlyName is the name dms has without FriendlyName (as package
// dms makes it: "dms on <computer>").
func DefaultFriendlyName() string {
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return "dms on " + host
}
