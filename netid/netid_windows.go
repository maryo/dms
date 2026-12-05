package netid

import (
	"encoding/binary"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var sendARP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SendARP")

// current asks Windows for the adapters with their gateways
// (GetAdaptersAddresses) and the gateways' MAC addresses (SendARP).
func current() ([]Network, error) {
	size := uint32(15000)
	var buf []byte
	for {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS|
			windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_DNS_SERVER,
			0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	var networks []Network
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			sa, err := g.Address.Sockaddr.Sockaddr()
			if err != nil {
				continue
			}
			in4, ok := sa.(*syscall.SockaddrInet4)
			if !ok {
				continue
			}
			ip := net.IP(in4.Addr[:]).To4()
			if ip.IsUnspecified() {
				continue
			}
			networks = append(networks, Network{Index: int(a.IfIndex),
				Interface: windows.UTF16PtrToString(a.FriendlyName), ID: windows.BytePtrToString(a.AdapterName),
				Gateway: ip, Router: arp(ip)})
			break
		}
	}
	return networks, nil
}

// arp is the MAC address of the IPv4 address (SendARP: from the cache, else
// asked on the network); "" none.
func arp(ip net.IP) string {
	var mac [8]byte
	n := uint32(len(mac))
	dest := binary.LittleEndian.Uint32(ip.To4()) // as in memory: network order
	if r, _, _ := sendARP.Call(uintptr(dest), 0, uintptr(unsafe.Pointer(&mac[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		return ""
	}
	return NormalMAC(net.HardwareAddr(mac[:n]).String())
}
