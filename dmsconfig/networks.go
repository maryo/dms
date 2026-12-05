package dmsconfig

import "github.com/anacrolix/dms/netid"

// Serves says whether dms serves on the network of the router (its MAC
// address, as netid tells it; "" unknown): on any network without
// AllowedNetworks or with ServeOnAnyNetwork, else on those allowed. A
// network without a router (a VPN's, a virtual one) is served always: the
// caller tells.
func (c *Config) Serves(router string) bool {
	if c.AllowedNetworks == nil || c.ServeOnAnyNetwork {
		return true
	}
	for mac := range c.AllowedNetworks {
		if m := netid.NormalMAC(mac); m != "" && m == router {
			return true
		}
	}
	return false
}
