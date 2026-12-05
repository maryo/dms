package main

import (
	"net"
	"testing"
)

func TestMakeIpNets(t *testing.T) {
	in := func(nets []*net.IPNet, ip string) bool {
		for _, n := range nets {
			if n.Contains(net.ParseIP(ip)) {
				return true
			}
		}
		return false
	}
	local := makeIpNets("")
	for ip, want := range map[string]bool{"192.168.1.13": true, "10.0.0.5": true, "172.20.1.1": true, "100.100.1.1": true,
		"127.0.0.1": true, "fe80::1": true, "fd12::1": true, "::1": true, "8.8.8.8": false, "2a00:1450::1": false} {
		if got := in(local, ip); got != want {
			t.Errorf("by default %s: %v", ip, got)
		}
	}
	nets := makeIpNets("0.0.0.0/0, ::/0")
	if !in(nets, "8.8.8.8") || !in(nets, "2a00:1450::1") {
		t.Error("all, spaced: not all")
	}
	nets = makeIpNets("192.168.1.13, 2001:db8::5")
	if !in(nets, "192.168.1.13") || in(nets, "192.168.1.14") || !in(nets, "2001:db8::5") || in(nets, "2001:db8::6") {
		t.Errorf("single addresses: %v", nets)
	}
}
