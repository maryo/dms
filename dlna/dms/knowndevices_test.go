package dms

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKnownDevices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	k, err := LoadKnownDevices(path)
	if err != nil {
		t.Fatal(err)
	}
	tv := DeviceDescription{UDN: "uuid:tv", DeviceType: "urn:schemas-upnp-org:device:MediaRenderer:1",
		Manufacturer: "Samsung Electronics", ModelName: "UE55H6200", ModelNumber: "AllShare1.0", FriendlyName: "[TV]Samsung LED55"}
	k.seen("192.168.1.13", tv)
	k.seen("192.168.1.13", DeviceDescription{UDN: "uuid:dial", DeviceType: "urn:dial-multiscreen-org:device:dialreceiver:1"})
	k.connected("192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", []DeviceDescription{tv}, "samsung + All TVs")
	k.connected("192.168.1.20", "VLC/3.0", nil, "All TVs")
	k.connected("127.0.0.1", "dms", nil, "")
	k.connected("192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", []DeviceDescription{tv}, "") // playing
	if err := k.Flush(); err != nil {
		t.Fatal(err)
	}
	got, err := ReadKnownDevices(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("the TV and VLC, not the other description nor dms: %+v", got)
	}
	d := got[0]
	if d.UDN != "uuid:tv" || d.Name != "[TV]Samsung LED55" || d.Profiles != "samsung + All TVs" || d.Connected.IsZero() || d.Address != "192.168.1.13" {
		t.Errorf("the TV, its profiles kept when playing: %+v", d)
	}
	if got[1].UDN != "" || got[1].Address != "192.168.1.20" || got[1].UserAgent != "VLC/3.0" {
		t.Errorf("a client without a description, by address: %+v", got[1])
	}

	// saved at most once a minute: the next change waits
	k.seen("192.168.1.14", tv)
	if b, _ := os.ReadFile(path); len(b) == 0 || string(b) == "" {
		t.Fatal("no file")
	}
	got, _ = ReadKnownDevices(path)
	if got[0].Address != "192.168.1.13" {
		t.Errorf("saved within the minute: %+v", got[0])
	}
	k.Flush()
	got, _ = ReadKnownDevices(path)
	if got[0].Address != "192.168.1.14" || got[0].Connected.IsZero() {
		t.Errorf("at its new address, still connected before: %+v", got[0])
	}

	// forgotten after 90 days unseen
	k.mu.Lock()
	k.devices["192.168.1.20"].Seen = time.Now().Add(-91 * 24 * time.Hour)
	k.changed()
	k.mu.Unlock()
	k.Flush()
	if got, _ = ReadKnownDevices(path); len(got) != 1 {
		t.Errorf("an old one kept: %+v", got)
	}
	k2, err := LoadKnownDevices(path)
	if err != nil || len(k2.devices) != 1 {
		t.Errorf("loaded: %v %v", k2, err)
	}
}
