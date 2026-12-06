// Package main is dms's config library for the settings GUI, built as a C
// archive (go build -buildmode=c-archive) and linked into it: the config
// read and changed as dms reads it, keeping its comments, without running
// dms. Strings are UTF-8; those returned are freed by dmscfg_free; err,
// when not NULL, is set to a message (else NULL) on failure.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/anacrolix/dms/dlna/dms/profiles"
	"github.com/anacrolix/dms/dmsconfig"
	"github.com/anacrolix/dms/netid"
)

func main() {}

func ret(s string, err error, errOut **C.char) *C.char {
	if err != nil {
		if errOut != nil {
			*errOut = C.CString(err.Error())
		}
		return nil
	}
	if errOut != nil {
		*errOut = nil
	}
	return C.CString(s)
}

// retJSON is ret of the value as JSON.
func retJSON(v any, err error, errOut **C.char) *C.char {
	var b []byte
	if err == nil {
		b, err = json.Marshal(v)
	}
	return ret(string(b), err, errOut)
}

// readConfig is the file's content, none for no file yet.
func readConfig(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// dmscfg_read is the config file's settings as JSON without comments ({}
// for no file yet).
//
//export dmscfg_read
func dmscfg_read(config *C.char, errOut **C.char) *C.char {
	data, err := readConfig(C.GoString(config))
	if err != nil {
		return ret("", err, errOut)
	}
	out, err := dmsconfig.Get(data, "")
	return ret(string(out), err, errOut)
}

// dmscfg_apply changes the config file by the changes, a JSON list of
// {"path": "Profiles.\"All\".PreferredSubtitleLanguages", "value": …} (set)
// or {"path": …} (unset; one not set is no error), all or none: the file is
// written only when dms would take the result. Its folder is made when
// there is none. 0: done.
//
//export dmscfg_apply
func dmscfg_apply(config *C.char, changes *C.char, errOut **C.char) C.int {
	path := C.GoString(config)
	err := func() error {
		var cs []struct {
			Path  string
			Value json.RawMessage
			// AllowedNetworks: these, with their names, on or commented out
			Networks *[]dmsconfig.Network
			On       bool
		}
		if err := json.Unmarshal([]byte(C.GoString(changes)), &cs); err != nil {
			return err
		}
		data, err := readConfig(path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		for _, c := range cs {
			if c.Networks != nil {
				data, err = dmsconfig.SetAllowedNetworks(data, *c.Networks, c.On, dir)
			} else if c.Value != nil {
				data, err = dmsconfig.Set(data, c.Path, string(c.Value), dir)
			} else if _, notSet := dmsconfig.Get(data, c.Path); notSet == nil {
				data, err = dmsconfig.Unset(data, c.Path, dir)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", c.Path, err)
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return dmsconfig.WriteFile(path, data)
	}()
	ret("", err, errOut)
	if err != nil {
		return 1
	}
	return 0
}

// dmscfg_locations are where dms keeps its data by the config, as JSON:
// {"Data": …, "Cache": …, "Bookmarks": …, "Devices": …, …}.
//
//export dmscfg_locations
func dmscfg_locations(config *C.char, errOut **C.char) *C.char {
	path := C.GoString(config)
	var c dmsconfig.Config
	data, err := readConfig(path)
	if err == nil && data != nil {
		_, err = dmsconfig.Parse(data, &c)
	}
	return retJSON(c.Locate(path), err, errOut)
}

// dmscfg_devices are the devices dms has seen, by its devices file, as
// JSON: a list of {"udn", "name", "manufacturer", "model", "address",
// "profiles", "seen", "connected", …}, sorted by name.
//
//export dmscfg_devices
func dmscfg_devices(config *C.char, errOut **C.char) *C.char {
	path := C.GoString(config)
	var c dmsconfig.Config
	data, err := readConfig(path)
	if err == nil && data != nil {
		_, err = dmsconfig.Parse(data, &c)
	}
	if err != nil {
		return ret("", err, errOut)
	}
	devices, err := profiles.ReadKnownDevices(c.Locate(path).Devices)
	if devices == nil {
		devices = []profiles.KnownDevice{}
	}
	profiles.SortKnownDevices(devices)
	return retJSON(devices, err, errOut)
}

// dmscfg_move_config puts the config file at from to to, with the data
// beside it (see dmsconfig.MoveConfig); retire: from set aside. 0: done.
//
//export dmscfg_move_config
func dmscfg_move_config(from, to *C.char, retire C.int, errOut **C.char) C.int {
	err := dmsconfig.MoveConfig(C.GoString(from), C.GoString(to), retire != 0)
	ret("", err, errOut)
	if err != nil {
		return 1
	}
	return 0
}

// dmscfg_forget_device takes the device (its UDN, else its address) out
// of the devices file: dms forgets it until it sees it again. 0: done.
//
//export dmscfg_forget_device
func dmscfg_forget_device(config, device *C.char, errOut **C.char) C.int {
	path := C.GoString(config)
	var c dmsconfig.Config
	data, err := readConfig(path)
	if err == nil && data != nil {
		_, err = dmsconfig.Parse(data, &c)
	}
	if err == nil {
		err = profiles.ForgetKnownDevice(c.Locate(path).Devices, C.GoString(device))
	}
	ret("", err, errOut)
	if err != nil {
		return 1
	}
	return 0
}

// dmscfg_device_defaults are the settings the device (its UDN, else its
// address) gets without a profile of its own, as JSON: {"Transcode":
// true, "BurnInSubtitles": "image", "PreferredSubtitleLanguages": […]}.
//
//export dmscfg_device_defaults
func dmscfg_device_defaults(config, device *C.char, errOut **C.char) *C.char {
	d, err := dmsconfig.DeviceDefaults(C.GoString(config), C.GoString(device))
	return retJSON(d, err, errOut)
}

// dmscfg_networks are the networks the computer is on, by their routers,
// and whether dms serves on them by the config file, as JSON: a list of
// {"Index", "Interface", "ID", "Gateway", "Router", "Served"}.
//
//export dmscfg_networks
func dmscfg_networks(config *C.char, errOut **C.char) *C.char {
	path := C.GoString(config)
	var c dmsconfig.Config
	data, err := readConfig(path)
	if err == nil && data != nil {
		_, err = dmsconfig.Parse(data, &c)
	}
	if err != nil {
		return ret("", err, errOut)
	}
	type served struct {
		netid.Network
		Served bool
	}
	networks, err := netid.Current()
	out := []served{}
	for _, n := range networks {
		out = append(out, served{n, c.Serves(n.Router)})
	}
	return retJSON(out, err, errOut)
}

// dmscfg_allowed_networks are the config's networks served on, with
// their names, as JSON: {"Networks": [{"MAC", "Name"}], "Present",
// "Commented"} (see dmsconfig.AllowedNetworks).
//
//export dmscfg_allowed_networks
func dmscfg_allowed_networks(config *C.char, errOut **C.char) *C.char {
	data, err := readConfig(C.GoString(config))
	if err != nil {
		return ret("", err, errOut)
	}
	networks, present, commented, err := dmsconfig.AllowedNetworks(data)
	if networks == nil {
		networks = []dmsconfig.Network{}
	}
	return retJSON(map[string]any{"Networks": networks, "Present": present, "Commented": commented}, err, errOut)
}

// dmscfg_default_name is the name dms has without FriendlyName.
//
//export dmscfg_default_name
func dmscfg_default_name() *C.char { return C.CString(dmsconfig.DefaultFriendlyName()) }

//export dmscfg_free
func dmscfg_free(s *C.char) { C.free(unsafe.Pointer(s)) }
