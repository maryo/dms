package netid

import (
	"encoding/binary"
	"net"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	sendARP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SendARP")

	wlanapi            = windows.NewLazySystemDLL("wlanapi.dll")
	wlanOpenHandle     = wlanapi.NewProc("WlanOpenHandle")
	wlanCloseHandle    = wlanapi.NewProc("WlanCloseHandle")
	wlanEnumInterfaces = wlanapi.NewProc("WlanEnumInterfaces")
	wlanQueryInterface = wlanapi.NewProc("WlanQueryInterface")
	wlanFreeMemory     = wlanapi.NewProc("WlanFreeMemory")
)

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
	wifi := wifiNetworks()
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
			id := windows.BytePtrToString(a.AdapterName)
			router, isWifi := wifi[strings.ToLower(id)]
			open := isWifi && router == ""
			if router == "" {
				router = arp(ip)
			}
			networks = append(networks, Network{Index: int(a.IfIndex),
				Interface: windows.UTF16PtrToString(a.FriendlyName), ID: id,
				Gateway: ip, Router: router, OpenWifi: open})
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

// The WLAN API's structures (wlanapi.h), as laid out in memory.
type (
	wlanInterfaceInfo struct {
		GUID        windows.GUID
		Description [256]uint16
		State       uint32
	}
	dot11SSID struct {
		Length uint32
		SSID   [32]byte
	}
	wlanConnection struct {
		State   uint32
		Mode    uint32
		Profile [256]uint16
		// WLAN_ASSOCIATION_ATTRIBUTES
		SSID     dot11SSID
		BSSType  uint32
		BSSID    [6]byte
		PhyType  uint32
		PhyIndex uint32
		Signal   uint32
		RxRate   uint32
		TxRate   uint32
		// WLAN_SECURITY_ATTRIBUTES
		SecurityEnabled int32
		OneXEnabled     int32
		AuthAlgorithm   uint32
		CipherAlgorithm uint32
	}
)

// wifiNetworks are the Wi-Fi interfaces connected, by their GUIDs ("{…}",
// lower case, as an adapter's name): "wifi:<name>" when the network has a
// password (WPA, WPA2, WPA3), "" when open (or WEP).
func wifiNetworks() map[string]string {
	out := map[string]string{}
	if wlanapi.Load() != nil {
		return out // no WLAN service: no Wi-Fi
	}
	var version uint32
	var h windows.Handle
	if r, _, _ := wlanOpenHandle.Call(2, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&h))); r != 0 {
		return out
	}
	defer wlanCloseHandle.Call(uintptr(h), 0)
	var list unsafe.Pointer
	if r, _, _ := wlanEnumInterfaces.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&list))); r != 0 || list == nil {
		return out
	}
	defer wlanFreeMemory.Call(uintptr(list))
	n := *(*uint32)(list)
	infos := unsafe.Slice((*wlanInterfaceInfo)(unsafe.Add(list, 8)), n)
	for i := range infos {
		if infos[i].State != 1 { // wlan_interface_state_connected
			continue
		}
		var size uint32
		var data unsafe.Pointer
		// wlan_intf_opcode_current_connection
		if r, _, _ := wlanQueryInterface.Call(uintptr(h), uintptr(unsafe.Pointer(&infos[i].GUID)), 7, 0,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), 0); r != 0 || data == nil {
			continue
		}
		c := (*wlanConnection)(data)
		name := string(c.SSID.SSID[:min(int(c.SSID.Length), 32)])
		// DOT11_AUTH_ALGO_80211_OPEN 1, _SHARED_KEY (WEP) 2
		password := c.SecurityEnabled != 0 && c.AuthAlgorithm != 1 && c.AuthAlgorithm != 2
		router := ""
		if password && name != "" {
			router = "wifi:" + name
		}
		out[strings.ToLower(infos[i].GUID.String())] = router
		wlanFreeMemory.Call(uintptr(data))
	}
	return out
}
