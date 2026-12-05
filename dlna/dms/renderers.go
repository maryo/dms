package dms

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Renderers' UPnP device descriptions, for profiles matching them (see
// ProfileMatch): devices announce themselves by SSDP NOTIFY messages,
// whose LOCATION is the URL of their description, and answer searches
// (M-SEARCH) the same way. dms reads the descriptions of devices it hears
// of, by their IP address: at its start it searches, and it searches the
// address of a client it hasn't heard of.

// DeviceDescription is what a device's UPnP description says of it.
type DeviceDescription struct {
	Location     string
	UDN          string // its UUID, "uuid:..."
	DeviceType   string
	Manufacturer string
	ModelName    string
	ModelNumber  string
	FriendlyName string
}

func (d DeviceDescription) field(name string) string {
	switch name {
	case "Manufacturer":
		return d.Manufacturer
	case "ModelName":
		return d.ModelName
	case "ModelNumber":
		return d.ModelNumber
	case "FriendlyName":
		return d.FriendlyName
	}
	return ""
}

const (
	// How long a description is kept after its device was last heard of.
	deviceForgetAfter = 24 * time.Hour
	// How often a description is read again when its device announces
	// itself.
	deviceRefreshAfter = time.Hour
	// How often an address not heard of is searched.
	deviceSearchEvery = 5 * time.Minute
)

type deviceEntry struct {
	desc     DeviceDescription
	fetched  time.Time // zero until read
	fetching bool
	seen     time.Time
}

// renderers keeps the device descriptions of the network's devices by
// their IP address.
type renderers struct {
	logger *slog.Logger
	mu     sync.Mutex
	byIP   map[string]map[string]*deviceEntry // by location
	// When addresses not heard of were last searched.
	searched map[string]time.Time
	client   http.Client
	// Told of each description read and each announcement of a device
	// whose description is known; may be nil.
	onSeen func(ip string, d DeviceDescription)
}

func newRenderers(logger *slog.Logger) *renderers {
	return &renderers{
		logger:   logger.With(slog.String("subsystem", "devices")),
		byIP:     map[string]map[string]*deviceEntry{},
		searched: map[string]time.Time{},
		client:   http.Client{Timeout: 5 * time.Second},
	}
}

// devices are the descriptions of the devices at the IP address; none
// known, the address is searched (in the background).
func (rs *renderers) devices(ip string) []DeviceDescription {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	var ret []DeviceDescription
	for loc, e := range rs.byIP[ip] {
		if time.Since(e.seen) > deviceForgetAfter {
			delete(rs.byIP[ip], loc)
			continue
		}
		if !e.fetched.IsZero() {
			ret = append(ret, e.desc)
		}
	}
	if len(rs.byIP[ip]) == 0 && time.Since(rs.searched[ip]) > deviceSearchEvery {
		rs.searched[ip] = time.Now()
		if addr := net.ParseIP(ip); addr != nil {
			go rs.search(&net.UDPAddr{IP: addr, Port: 1900}, nil)
		}
	}
	return ret
}

// announced notes a device at the location heard of from sender, and reads
// its description if it isn't known or is old.
func (rs *renderers) announced(location string, sender net.IP) {
	u, err := url.Parse(location)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	// only a description at the sender's address: it is the device's
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.Equal(sender) {
		return
	}
	ip := sender.String()
	rs.mu.Lock()
	if rs.byIP[ip] == nil {
		rs.byIP[ip] = map[string]*deviceEntry{}
	}
	e := rs.byIP[ip][location]
	if e == nil {
		e = &deviceEntry{}
		rs.byIP[ip][location] = e
	}
	e.seen = time.Now()
	fetch := !e.fetching && time.Since(e.fetched) > deviceRefreshAfter
	if fetch {
		e.fetching = true
	}
	known, desc := !e.fetched.IsZero(), e.desc
	rs.mu.Unlock()
	if known && !fetch && rs.onSeen != nil {
		rs.onSeen(ip, desc)
	}
	if fetch {
		go rs.fetch(ip, location, e)
	}
}

func (rs *renderers) fetch(ip, location string, e *deviceEntry) {
	d, err := rs.readDescription(location)
	rs.mu.Lock()
	e.fetching = false
	changed := false
	if err == nil {
		changed = e.desc != d
		e.desc, e.fetched = d, time.Now()
	}
	rs.mu.Unlock()
	if err != nil {
		rs.logger.Debug("device description", "location", location, "error", err)
		return
	}
	if rs.onSeen != nil {
		rs.onSeen(ip, d)
	}
	if changed {
		level := slog.LevelDebug
		if strings.Contains(d.DeviceType, ":MediaRenderer:") {
			level = slog.LevelInfo
		}
		rs.logger.Log(context.Background(), level, "device", "ip", ip, "type", d.DeviceType,
			"manufacturer", d.Manufacturer, "model_name", d.ModelName, "model_number", d.ModelNumber, "friendly_name", d.FriendlyName, "udn", d.UDN)
	}
}

func (rs *renderers) readDescription(location string) (DeviceDescription, error) {
	resp, err := rs.client.Get(location)
	if err != nil {
		return DeviceDescription{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DeviceDescription{}, fmt.Errorf("%s", resp.Status)
	}
	var root struct {
		Device struct {
			DeviceType   string `xml:"deviceType"`
			FriendlyName string `xml:"friendlyName"`
			Manufacturer string `xml:"manufacturer"`
			ModelName    string `xml:"modelName"`
			ModelNumber  string `xml:"modelNumber"`
			UDN          string `xml:"UDN"`
		} `xml:"device"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&root); err != nil {
		return DeviceDescription{}, err
	}
	t := strings.TrimSpace
	return DeviceDescription{
		Location:     location,
		UDN:          t(root.Device.UDN),
		DeviceType:   t(root.Device.DeviceType),
		Manufacturer: t(root.Device.Manufacturer),
		ModelName:    t(root.Device.ModelName),
		ModelNumber:  t(root.Device.ModelNumber),
		FriendlyName: t(root.Device.FriendlyName),
	}, nil
}

// onNotify takes an SSDP NOTIFY of a device announcing itself.
func (rs *renderers) onNotify(req *http.Request, sender *net.UDPAddr) {
	if req.Header.Get("NTS") != "ssdp:alive" {
		return
	}
	if loc := req.Header.Get("Location"); loc != "" {
		rs.announced(loc, sender.IP)
	}
}

// search sends an SSDP search for root devices to dst (the multicast
// address, or a device's) from the interface (nil: as the system routes
// it), and takes the answers for a few seconds.
func (rs *renderers) search(dst *net.UDPAddr, ifi *net.Interface) {
	laddr := &net.UDPAddr{}
	if ifi != nil {
		addrs, err := ifi.Addrs()
		if err != nil {
			return
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast() {
				laddr.IP = n.IP
				break
			}
		}
		if laddr.IP == nil {
			return
		}
	}
	conn, err := net.ListenUDP("udp4", laddr)
	if err != nil {
		rs.logger.Debug("search", "error", err)
		return
	}
	defer conn.Close()
	const mx = 2
	msg := fmt.Sprintf("M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nMX: %d\r\nST: upnp:rootdevice\r\n\r\n", dst, mx)
	if _, err := conn.WriteToUDP([]byte(msg), dst); err != nil {
		rs.logger.Debug("search", "to", dst, "error", err)
		return
	}
	conn.SetReadDeadline(time.Now().Add((mx + 1) * time.Second))
	b := make([]byte, 65536)
	for {
		n, from, err := conn.ReadFromUDP(b)
		if err != nil {
			return
		}
		resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(b[:n])), nil)
		if err != nil {
			continue
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			rs.announced(loc, from.IP)
		}
	}
}

// searchAll searches the network of each interface.
func (rs *renderers) searchAll(interfaces []net.Interface) {
	group := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	var wg sync.WaitGroup
	for i := range interfaces {
		ifi := &interfaces[i]
		if ifi.Flags&ssdpInterfaceFlags != ssdpInterfaceFlags || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			rs.search(group, ifi)
		}()
	}
	wg.Wait()
}
