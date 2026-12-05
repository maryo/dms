package netid

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"net"
	"os"
	"strings"
	"time"
)

// current reads the default routes (/proc/net/route) and their gateways'
// MAC addresses (/proc/net/arp; one not there yet is asked for by a packet
// to the gateway).
func current() ([]Network, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var networks []Network
	s := bufio.NewScanner(f)
	s.Scan() // the header
	for s.Scan() {
		fields := strings.Fields(s.Text())
		// Iface Destination Gateway Flags …: the default route, RTF_GATEWAY
		if len(fields) < 4 || fields[1] != "00000000" {
			continue
		}
		gw, err := hex.DecodeString(fields[2])
		if err != nil || len(gw) != 4 {
			continue
		}
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, binary.LittleEndian.Uint32(gw))
		i, err := net.InterfaceByName(fields[0])
		if err != nil {
			continue
		}
		networks = append(networks, Network{Index: i.Index, Interface: i.Name, ID: i.Name, Gateway: ip})
	}
	for k := range networks {
		networks[k].Router = arp(networks[k].Gateway, networks[k].Interface)
		if networks[k].Router == "" {
			// ask: the kernel resolves it on sending
			if c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: networks[k].Gateway, Port: 9}); err == nil {
				c.Write([]byte{0})
				c.Close()
				time.Sleep(200 * time.Millisecond)
				networks[k].Router = arp(networks[k].Gateway, networks[k].Interface)
			}
		}
	}
	return networks, nil
}

// arp is the MAC address of the IP on the interface, as /proc/net/arp has
// it; "" none.
func arp(ip net.IP, iface string) string {
	f, err := os.Open("/proc/net/arp")
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Scan()
	for s.Scan() {
		// IP address, HW type, Flags, HW address, Mask, Device
		fields := strings.Fields(s.Text())
		if len(fields) >= 6 && fields[0] == ip.String() && fields[5] == iface {
			return NormalMAC(fields[3])
		}
	}
	return ""
}
