package dmsconfig

import (
	"reflect"
	"strings"
	"testing"
)

func TestServes(t *testing.T) {
	home := []string{"98:3B:67:A5:C2:A0"}
	for _, c := range []struct {
		name   string
		c      Config
		router string
		want   bool
	}{
		{"no list: any", Config{}, "02:00:00:00:00:01", true},
		{"listed, any case", Config{AllowedNetworks: home}, "98:3b:67:a5:c2:a0", true},
		{"not listed", Config{AllowedNetworks: home}, "02:00:00:00:00:01", false},
		{"router unknown", Config{AllowedNetworks: home}, "", false},
		{"empty list: none", Config{AllowedNetworks: []string{}}, "98:3b:67:a5:c2:a0", false},
	} {
		if got := c.c.Serves(c.router); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestSetAllowedNetworks(t *testing.T) {
	dir := t.TempDir()
	data := []byte("{\r\n  \"FriendlyName\": \"x\",\r\n  // where\r\n  \"Path\": []\r\n}\r\n")
	nets := []Network{{"98:3B:67:A5:C2:A0", "Síť"}, {"02:00:00:00:00:01", ""}}
	on, err := SetAllowedNetworks(data, nets, true, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\r\n  \"FriendlyName\": \"x\",\r\n  // where\r\n  \"Path\": [],\r\n  \"AllowedNetworks\": [\r\n    \"98:3b:67:a5:c2:a0\", // Síť\r\n    \"02:00:00:00:00:01\"\r\n  ]\r\n}\r\n"
	if string(on) != want {
		t.Errorf("on:\n%s\nwant\n%s", on, want)
	}
	got, present, commented, err := AllowedNetworks(on)
	if err != nil || !present || commented || !reflect.DeepEqual(got, []Network{{"98:3b:67:a5:c2:a0", "Síť"}, {"02:00:00:00:00:01", ""}}) {
		t.Errorf("read on: %v %v %v %v", got, present, commented, err)
	}
	var c Config
	if _, err := Parse(on, &c); err != nil || len(c.AllowedNetworks) != 2 {
		t.Errorf("as dms reads it: %v %v", c.AllowedNetworks, err)
	}
	// any network: commented out where it was, then back
	off, err := SetAllowedNetworks(on, got, false, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(off), "  // \"AllowedNetworks\": [\r\n  //   \"98:3b:67:a5:c2:a0\", // Síť\r\n") {
		t.Errorf("off:\n%s", off)
	}
	c = Config{}
	if _, err := Parse(off, &c); err != nil || c.AllowedNetworks != nil {
		t.Errorf("off, as dms reads it: %v %v", c.AllowedNetworks, err)
	}
	got, present, commented, err = AllowedNetworks(off)
	if err != nil || present || !commented || len(got) != 2 || got[0].Name != "Síť" {
		t.Errorf("read off: %v %v %v %v", got, present, commented, err)
	}
	back, err := SetAllowedNetworks(off, got, true, dir)
	if err != nil || string(back) != want {
		t.Errorf("back on:\n%s\nwant\n%s\n%v", back, want, err)
	}
	// in the middle, with a comment before it: kept
	mid := []byte("{\n  // the networks\n  \"AllowedNetworks\": [\"98:3b:67:a5:c2:a0\"],\n  \"Path\": []\n}\n")
	off, err = SetAllowedNetworks(mid, []Network{{"98:3b:67:a5:c2:a0", "Home"}}, false, dir)
	if err != nil || !strings.HasPrefix(string(off), "{\n  // the networks\n  // \"AllowedNetworks\": [\n") || !strings.Contains(string(off), "// ],\n  \"Path\"") {
		t.Errorf("middle off:\n%s %v", off, err)
	}
	on, err = SetAllowedNetworks(off, []Network{{"98:3b:67:a5:c2:a0", "Home"}}, true, dir)
	if err != nil || !strings.HasPrefix(string(on), "{\n  // the networks\n  \"AllowedNetworks\": [\n    \"98:3b:67:a5:c2:a0\" // Home\n  ],\n  \"Path\"") {
		t.Errorf("middle on:\n%s %v", on, err)
	}
	// none, empty: nothing left commented
	if none, err := SetAllowedNetworks(data, nil, false, dir); err != nil || string(none) != string(data) {
		t.Errorf("none:\n%s %v", none, err)
	}
	if empty, err := SetAllowedNetworks(data, nil, true, dir); err != nil || !strings.Contains(string(empty), "\"AllowedNetworks\": []") {
		t.Errorf("empty:\n%s %v", empty, err)
	}
}

// TestOneLineNetwork: a list of one on one line, named after it.
func TestOneLineNetwork(t *testing.T) {
	for _, data := range []string{
		"{\n  \"AllowedNetworks\": [\"98:3b:67:a5:c2:a0\"] // Home\n}\n",
		"{\n  \"AllowedNetworks\": [\"98:3b:67:a5:c2:a0\"], // Home\n  \"Path\": []\n}\n",
		"{\n  \"AllowedNetworks\": [\"98:3b:67:a5:c2:a0\"] /* x */, // Home\n  \"Path\": []\n}\n",
		"{\n  // \"AllowedNetworks\": [\"98:3b:67:a5:c2:a0\"], // Home\n  \"Path\": []\n}\n",
	} {
		got, _, _, err := AllowedNetworks([]byte(data))
		if err != nil || !reflect.DeepEqual(got, []Network{{"98:3b:67:a5:c2:a0", "Home"}}) {
			t.Errorf("%q: %v %v", data, got, err)
			continue
		}
		out, err := SetAllowedNetworks([]byte(data), append(got, Network{"02:00:00:00:00:01", "Work"}), true, t.TempDir())
		if err != nil {
			t.Errorf("%q: %v", data, err)
			continue
		}
		if strings.Count(string(out), "Home") != 1 || !strings.Contains(string(out), "\"98:3b:67:a5:c2:a0\", // Home\n") {
			t.Errorf("%q:\n%s", data, out)
		}
	}
	// several on one line: not named by it
	got, _, _, _ := AllowedNetworks([]byte("{\"AllowedNetworks\": [\"98:3b:67:a5:c2:a0\", \"02:00:00:00:00:01\"] // Home\n}"))
	if got[0].Name != "" || got[1].Name != "" {
		t.Errorf("several: %v", got)
	}
}
