package dms

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bookmarks are where renderers stopped playing videos (Samsung TVs send
// X_SetBookmark and resume from the position given back in sec:dcmInfo),
// each renderer's own, by its UUID (the UDN of its UPnP device
// description), kept in a JSON file. The file also keeps which renderer
// was last at each IP address: after dms starts, a renderer is known by
// its address before its description is read again.
type Bookmarks struct {
	path string
	// Positions under this (stopped right at the start, or played to the
	// end) remove the bookmark.
	minSeconds int
	mu         sync.Mutex
	file       bookmarksFile
	// key is the path on the disk of an object's file, which bookmarks are
	// kept by (see useFilePaths); nil: by the object path itself.
	key func(objectPath string) string
}

type bookmarksFile struct {
	// By UUID.
	Devices map[string]*deviceBookmarks
	// UUID by IP address.
	Addresses map[string]string
}

type deviceBookmarks struct {
	Name string `json:",omitempty"` // its friendly name, for reading the file
	// Seconds by the file's path on the disk (by object path in older files).
	Positions map[string]int
	// What it played last in each folder (see MarkLastPlayed): a file or
	// folder in it, by the folder's; paths as in Positions.
	LastPlayed map[string]string `json:",omitempty"`
}

// DefaultBookmarkMinSeconds is MiniDLNA's.
const DefaultBookmarkMinSeconds = 30

// LoadBookmarks reads the bookmarks file, if there is one yet; positions
// under minSeconds remove a bookmark.
func LoadBookmarks(path string, minSeconds int) (*Bookmarks, error) {
	b := &Bookmarks{path: path, minSeconds: minSeconds}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		d := json.NewDecoder(strings.NewReader(string(data)))
		d.DisallowUnknownFields()
		if err := d.Decode(&b.file); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if b.file.Devices == nil {
		b.file.Devices = map[string]*deviceBookmarks{}
	}
	if b.file.Addresses == nil {
		b.file.Addresses = map[string]string{}
	}
	return b, nil
}

// useFilePaths keeps the bookmarks by their files' paths on the disk, as
// key gives them, so that they stay when the folders served are set
// differently (and their object paths change). Those kept by object path
// (by an older dms) are moved over, as the folders are set now.
func (b *Bookmarks) useFilePaths(key func(objectPath string) string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.key = key
	moved := false
	move := func(k string) string {
		if filepath.IsAbs(k) {
			return k
		}
		if p := key(k); p != "" {
			moved = true
			return p
		}
		return k
	}
	for _, d := range b.file.Devices {
		if d.Positions != nil {
			positions := make(map[string]int, len(d.Positions))
			for k, v := range d.Positions {
				positions[move(k)] = v
			}
			d.Positions = positions
		}
		if d.LastPlayed != nil {
			last := make(map[string]string, len(d.LastPlayed))
			for k, v := range d.LastPlayed {
				last[move(k)] = move(v)
			}
			d.LastPlayed = last
		}
	}
	if moved {
		b.save()
	}
}

// keyOf is what the object's bookmarks are kept by.
func (b *Bookmarks) keyOf(objectPath string) string {
	if b.key == nil {
		return objectPath
	}
	return b.key(objectPath)
}

// Get is the renderer's position in seconds; 0 for none.
func (b *Bookmarks) Get(device, objectPath string) int {
	if b == nil || device == "" {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d := b.file.Devices[device]; d != nil {
		return d.Positions[b.keyOf(objectPath)]
	}
	return 0
}

// Set keeps the renderer's position and saves the file; positions under
// the minimum remove the bookmark.
func (b *Bookmarks) Set(device, objectPath string, seconds int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := b.keyOf(objectPath)
	d := b.file.Devices[device]
	if seconds < b.minSeconds || seconds <= 0 {
		if d == nil {
			return nil
		}
		if _, ok := d.Positions[key]; !ok {
			return nil
		}
		delete(d.Positions, key)
	} else {
		if d == nil {
			d = &deviceBookmarks{}
			b.file.Devices[device] = d
		}
		if d.Positions == nil {
			d.Positions = map[string]int{}
		}
		d.Positions[key] = seconds
	}
	return b.save()
}

// device is the UUID of the renderer last at the address, "" if none.
func (b *Bookmarks) device(ip string) string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.file.Addresses[ip]
}

// remember notes the renderer at the address, and its name; saved when it
// changes.
func (b *Bookmarks) remember(ip, device, name string) {
	if b == nil || device == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := b.file.Addresses[ip] != device
	b.file.Addresses[ip] = device
	d := b.file.Devices[device]
	if d == nil {
		d = &deviceBookmarks{}
		b.file.Devices[device] = d
	}
	if name != "" && d.Name != name {
		d.Name, changed = name, true
	}
	if changed {
		b.save()
	}
}

func (b *Bookmarks) save() error {
	data, err := json.MarshalIndent(b.file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}

// deviceID is the UUID of the renderer making the request: of its device
// description (the MediaRenderer's of those at its address), else of the
// renderer last at its address; "" if unknown.
func (s *Server) deviceID(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	var devices []DeviceDescription
	if s.renderers != nil {
		devices = s.renderers.devices(ip)
	}
	if d, ok := mainDevice(devices); ok {
		s.Bookmarks.remember(ip, d.UDN, d.FriendlyName)
		return d.UDN
	}
	return s.Bookmarks.device(ip)
}

// mainDevice is the description of the renderer of those at an address:
// the MediaRenderer, else the first by UDN, of those with a UDN.
func mainDevice(devices []DeviceDescription) (DeviceDescription, bool) {
	devices = slices.DeleteFunc(slices.Clone(devices), func(d DeviceDescription) bool { return d.UDN == "" })
	if len(devices) == 0 {
		return DeviceDescription{}, false
	}
	slices.SortFunc(devices, func(a, b DeviceDescription) int {
		ra, rb := strings.Contains(a.DeviceType, ":MediaRenderer:"), strings.Contains(b.DeviceType, ":MediaRenderer:")
		if ra != rb {
			if ra {
				return -1
			}
			return 1
		}
		return strings.Compare(a.UDN, b.UDN)
	})
	return devices[0], true
}

// setBookmark handles X_SetBookmark: the position of the renderer asking.
// A renderer not known yet is waited for a while: dms reads its
// description.
func (me *contentDirectoryService) setBookmark(argsXML []byte, r *http.Request) error {
	var args struct {
		ObjectID  string
		PosSecond string
	}
	if err := xml.Unmarshal(argsXML, &args); err != nil {
		return err
	}
	sec, err := strconv.Atoi(strings.TrimSpace(args.PosSecond))
	if err != nil {
		return fmt.Errorf("PosSecond %q: %w", args.PosSecond, err)
	}
	obj, err := me.objectFromID(args.ObjectID)
	if err != nil {
		return err
	}
	if me.Bookmarks == nil {
		return nil
	}
	device := me.deviceID(r)
	for deadline := time.Now().Add(5 * time.Second); device == "" && time.Now().Before(deadline); {
		time.Sleep(250 * time.Millisecond)
		device = me.deviceID(r)
	}
	if device == "" {
		me.Logger.Info("bookmark not kept: renderer unknown (no UPnP description)", "client", r.RemoteAddr, "path", obj.Path, "seconds", sec)
		return nil
	}
	me.Logger.Info("bookmark", "device", device, "path", obj.Path, "seconds", sec)
	return me.Bookmarks.Set(device, obj.Path, sec)
}

// dcmInfo is a video's sec:dcmInfo with the renderer's bookmark, as
// MiniDLNA gives it; empty without one.
func (me *contentDirectoryService) dcmInfo(device, objectPath, title string) string {
	sec := me.Bookmarks.Get(device, objectPath)
	if sec <= 0 {
		return ""
	}
	me.Logger.Debug("bookmark offered", "device", device, "path", objectPath, "seconds", sec)
	return fmt.Sprintf("CREATIONDATE=0,FOLDER=%s,BM=%d", title, sec)
}
