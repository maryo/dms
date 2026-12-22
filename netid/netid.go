// Package netid tells the networks a computer is on, for dms to serve only
// on networks the user named so (Config.AllowedNetworks), a laptop's home,
// not a café's: a Wi-Fi by its name, and only one with a password (WPA,
// WPA2, WPA3: the computer joins it only if the network knows the password
// too, so one of the same name set up by someone else can't pass for it),
// "wifi:<name>"; a cable's by its router, the MAC address of the
// interface's default gateway (no password to go by there), and so an open
// Wi-Fi: weaker, as the router's address alone is no secret (the Wi-Fi it
// runs sends one next to it to anyone near), but better than nothing. Told
// by its name on Windows; elsewhere every network by its router, as
// before.
package netid

import (
	"net"
	"strings"
	"sync"
	"time"
)

// Network is the network an interface is on.
type Network struct {
	Index     int    // the interface's
	Interface string // its name
	// The system's identity of the interface: on Windows its adapter's
	// GUID ("{…}"), elsewhere its name.
	ID      string
	Gateway net.IP // its default gateway (IPv4)
	// What the network is told by: "wifi:<name>" for a Wi-Fi with a
	// password, else the gateway's MAC address, "aa:bb:cc:dd:ee:ff"; ""
	// when not known.
	Router string
	// A Wi-Fi without a password (told by its router alone).
	OpenWifi bool
}

// Current are the networks of the interfaces with a default gateway; an
// interface without one (a VPN's, a virtual one) has none.
func Current() ([]Network, error) { return current() }

// Normal is what a network is told by as Network.Router has it: a Wi-Fi's
// "wifi:<name>" as it is, a MAC address as NormalMAC; "" for none.
func Normal(router string) string {
	if strings.HasPrefix(router, "wifi:") && len(router) > len("wifi:") {
		return router
	}
	return NormalMAC(router)
}

// NormalMAC is the MAC address as Network.Router has it: lower case,
// colons; "" for none.
func NormalMAC(mac string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil || len(hw) == 0 {
		return ""
	}
	for _, b := range hw {
		if b != 0 {
			return hw.String()
		}
	}
	return "" // 00:00:00:00:00:00: not resolved
}

// Watch tells the networks of the interfaces and which interface has an
// address, asked again when what it knows is older than maxAge: when asked
// (announcing, answering, serving), not on its own.
type Watch struct {
	mu      sync.Mutex
	maxAge  time.Duration
	asked   time.Time
	byIndex map[int]Network
	byIP    map[string]int
	changed func()
}

// NewWatch tells the networks, asked again when older than maxAge (0:
// each time);
// changed, if set, is called when they change (the first time too).
func NewWatch(maxAge time.Duration, changed func()) *Watch {
	return &Watch{maxAge: maxAge, changed: changed}
}

// fresh asks again when what it knows is too old. Called locked.
func (w *Watch) fresh() {
	if w.maxAge > 0 && !w.asked.IsZero() && time.Since(w.asked) < w.maxAge {
		return
	}
	w.asked = time.Now()
	networks, _ := current()
	byIndex := map[int]Network{}
	for _, n := range networks {
		byIndex[n.Index] = n
	}
	byIP := map[string]int{}
	if ifs, err := net.Interfaces(); err == nil {
		for _, i := range ifs {
			addrs, _ := i.Addrs()
			for _, a := range addrs {
				if ipn, ok := a.(*net.IPNet); ok {
					byIP[ipn.IP.String()] = i.Index
				}
			}
		}
	}
	differ := w.byIndex == nil || len(byIndex) != len(w.byIndex)
	for i, n := range byIndex {
		differ = differ || w.byIndex[i].Router != n.Router
	}
	w.byIndex, w.byIP = byIndex, byIP
	if differ && w.changed != nil {
		go w.changed()
	}
}

// Network is the network of the interface; false: none (no gateway).
func (w *Watch) Network(index int) (Network, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fresh()
	n, ok := w.byIndex[index]
	return n, ok
}

// Index is the interface with the address; false: none known.
func (w *Watch) Index(ip net.IP) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fresh()
	i, ok := w.byIP[ip.String()]
	return i, ok
}
