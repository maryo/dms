package dmsconfig

import (
	"fmt"
	"os"
	"os/user"
)

// DefaultFriendlyName is the name dms has without FriendlyName (as package
// dms makes it: "dms 1: <user> on <computer>").
func DefaultFriendlyName() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return fmt.Sprintf("dms 1: %s on %s", u.Name, host)
}
