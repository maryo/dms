package dms

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/dms/dlna/dms/profiles"
)

// KnownDevices are the renderers dms saw on the network and the clients
// that used it, kept in a JSON file for a settings GUI to show: what they
// are, the profiles they got, when they were last seen
// and last connected. The file is written at most once a minute; devices
// not seen for 90 days are dropped.
type KnownDevices struct {
	path    string
	mu      sync.Mutex
	devices map[string]*KnownDevice // by UDN, else (clients without a description) by address
	saved   time.Time
	dirty   bool        // changed since saved
	timer   *time.Timer // a save pending
	// what the file had when read or last written, and when: a device
	// taken out of it since (a GUI forgetting it) is forgotten, unless
	// seen again since
	written   map[string]bool
	writtenAt time.Time
}

// knownDevicesSaveEvery is how often the file is written at most.
const knownDevicesSaveEvery = time.Minute

// LoadKnownDevices reads the file, if there is one yet.
func LoadKnownDevices(path string) (*KnownDevices, error) {
	k := &KnownDevices{path: path, devices: map[string]*KnownDevice{}}
	devices, err := ReadKnownDevices(path)
	if err != nil {
		return nil, err
	}
	k.written = map[string]bool{}
	for _, d := range devices {
		k.devices[knownKey(&d)] = &d
		k.written[knownKey(&d)] = true
	}
	if fi, err := os.Stat(path); err == nil {
		k.writtenAt = fi.ModTime()
	}
	return k, nil
}

func knownKey(d *KnownDevice) string {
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
	describeKnown(d, ip, desc)
	d.Seen = time.Now()
	k.changed()
}

func describeKnown(d *KnownDevice, ip string, desc DeviceDescription) {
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
		describeKnown(d, ip, desc)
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
	k.dropForgotten()
	devices := []KnownDevice{}
	for key, d := range k.devices {
		if time.Since(d.Seen) > profiles.ForgetAfter {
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
	if err := os.Rename(tmp, k.path); err != nil {
		return err
	}
	k.written = map[string]bool{}
	for _, d := range devices {
		k.written[knownKey(&d)] = true
	}
	if fi, err := os.Stat(k.path); err == nil {
		k.writtenAt = fi.ModTime()
	}
	return nil
}

// dropForgotten forgets the devices taken out of the file since it was
// last written (see profiles.ForgetKnownDevice), unless seen again after.
// Called locked.
func (k *KnownDevices) dropForgotten() {
	fi, err := os.Stat(k.path)
	if err != nil || !fi.ModTime().After(k.writtenAt) {
		return
	}
	devices, err := ReadKnownDevices(k.path)
	if err != nil {
		return
	}
	in := map[string]bool{}
	for _, d := range devices {
		in[knownKey(&d)] = true
	}
	for key := range k.written {
		if d := k.devices[key]; d != nil && !in[key] && !d.Seen.After(fi.ModTime()) {
			delete(k.devices, key)
		}
	}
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
