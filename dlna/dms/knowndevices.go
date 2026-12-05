package dms

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// KnownDevices are the renderers dms saw on the network and the clients
// that used it, kept in a JSON file for a settings GUI to show (dms service
// devices): what they are, the profiles they got, when they were last seen
// and last connected. The file is written at most once a minute; devices
// not seen for 90 days are dropped.
type KnownDevices struct {
	path    string
	mu      sync.Mutex
	devices map[string]*KnownDevice // by UDN, else (clients without a description) by address
	saved   time.Time
	dirty   bool        // changed since saved
	timer   *time.Timer // a save pending
}

// KnownDevice is a device in the file.
type KnownDevice struct {
	UDN          string `json:"udn,omitempty"`
	Name         string `json:"name,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Model        string `json:"model,omitempty"`
	ModelNumber  string `json:"modelNumber,omitempty"`
	// Of a client that connected.
	UserAgent string `json:"userAgent,omitempty"`
	Address   string `json:"address"`
	// The profiles applied to it, in their order, when it last browsed.
	Profiles string `json:"profiles,omitempty"`
	// When it was last heard of on the network, or connected.
	Seen time.Time `json:"seen"`
	// When it last browsed or played; zero: never.
	Connected time.Time `json:"connected,omitzero"`
}

const (
	knownDevicesSaveEvery   = time.Minute
	knownDevicesForgetAfter = 90 * 24 * time.Hour
)

// LoadKnownDevices reads the file, if there is one yet.
func LoadKnownDevices(path string) (*KnownDevices, error) {
	k := &KnownDevices{path: path, devices: map[string]*KnownDevice{}}
	devices, err := ReadKnownDevices(path)
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		k.devices[d.key()] = &d
	}
	return k, nil
}

// ReadKnownDevices are the devices in the file, those seen in the last 90
// days; none without a file.
func ReadKnownDevices(path string) ([]KnownDevice, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var devices []KnownDevice
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	ret := devices[:0]
	for _, d := range devices {
		if time.Since(d.Seen) <= knownDevicesForgetAfter {
			ret = append(ret, d)
		}
	}
	return ret, nil
}

func (d *KnownDevice) key() string {
	if d.UDN != "" {
		return d.UDN
	}
	return d.Address
}

// seen notes a renderer heard of on the network.
func (k *KnownDevices) seen(ip string, desc DeviceDescription) {
	if k == nil || desc.UDN == "" || !strings.Contains(desc.DeviceType, ":MediaRenderer:") {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	d := k.devices[desc.UDN]
	if d == nil {
		d = &KnownDevice{}
		k.devices[desc.UDN] = d
	}
	d.describe(ip, desc)
	d.Seen = time.Now()
	k.changed()
}

func (d *KnownDevice) describe(ip string, desc DeviceDescription) {
	d.UDN, d.Name, d.Manufacturer = desc.UDN, desc.FriendlyName, desc.Manufacturer
	d.Model, d.ModelNumber, d.Address = desc.ModelName, desc.ModelNumber, ip
}

// connected notes a client browsing or playing: the renderer of its
// description, else the address; profiles "": as they were.
func (k *KnownDevices) connected(ip, userAgent string, devices []DeviceDescription, profiles string) {
	if k == nil {
		return
	}
	if addr := net.ParseIP(ip); addr == nil || addr.IsLoopback() {
		return // dms itself
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	key := ip
	desc, described := mainDevice(devices)
	if described {
		key = desc.UDN
	}
	d := k.devices[key]
	if d == nil {
		d = &KnownDevice{}
		k.devices[key] = d
	}
	if described {
		d.describe(ip, desc)
	} else {
		d.Address = ip
	}
	if userAgent != "" {
		d.UserAgent = userAgent
	}
	if profiles != "" {
		d.Profiles = profiles
	}
	d.Seen = time.Now()
	d.Connected = d.Seen
	k.changed()
}

// changed saves the file now or, saved in the last minute, when the minute
// is over. Called locked.
func (k *KnownDevices) changed() {
	k.dirty = true
	if k.timer != nil {
		return
	}
	k.timer = time.AfterFunc(time.Until(k.saved.Add(knownDevicesSaveEvery)), func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.timer = nil
		if !k.dirty {
			return // flushed meanwhile
		}
		if err := k.save(); err != nil {
			slog.Warn("devices file", "error", err)
		}
	})
}

// Flush saves what isn't saved yet: when dms stops.
func (k *KnownDevices) Flush() error {
	if k == nil {
		return nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.timer != nil {
		k.timer.Stop()
		k.timer = nil
	}
	if !k.dirty {
		return nil
	}
	return k.save()
}

// save writes the file. Called locked.
func (k *KnownDevices) save() error {
	k.saved, k.dirty = time.Now(), false
	devices := []KnownDevice{}
	for key, d := range k.devices {
		if time.Since(d.Seen) > knownDevicesForgetAfter {
			delete(k.devices, key)
			continue
		}
		devices = append(devices, *d)
	}
	SortKnownDevices(devices)
	data, err := json.MarshalIndent(devices, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(k.path), 0o755); err != nil {
		return err
	}
	tmp := k.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, k.path)
}

// SortKnownDevices sorts by name, then address.
func SortKnownDevices(devices []KnownDevice) {
	name := func(d KnownDevice) string {
		if d.Name != "" {
			return d.Name
		}
		return d.UserAgent
	}
	slices.SortFunc(devices, func(a, b KnownDevice) int {
		if c := strings.Compare(strings.ToLower(name(a)), strings.ToLower(name(b))); c != 0 {
			return c
		}
		return strings.Compare(a.Address, b.Address)
	})
}

// noteConnected notes the client of the request as connected.
func (s *Server) noteConnected(r *http.Request, profiles string) {
	if s.KnownDevices == nil {
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	var devices []DeviceDescription
	if s.renderers != nil {
		devices = s.renderers.devices(ip)
	}
	s.KnownDevices.connected(ip, r.UserAgent(), devices, profiles)
}
