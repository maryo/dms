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
		{"a Wi-Fi by its name", Config{AllowedNetworks: []string{"wifi:Home"}}, "wifi:Home", true},
		{"another Wi-Fi", Config{AllowedNetworks: []string{"wifi:Home"}}, "wifi:Home 2", false},
		{"empty list: none", Config{AllowedNetworks: []string{}}, "98:3b:67:a5:c2:a0", false},
	} {
		if got := c.c.Serves(c.router); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestSetAllowedNetworks(t *testing.T) {
	dir := t.TempDir()
	data := []byte("{\r\n  \"friendlyName\": \"x\",\r\n  // where\r\n  \"folders\": []\r\n}\r\n")
	nets := []Network{{"98:3B:67:A5:C2:A0", "Síť"}, {"02:00:00:00:00:01", ""}}
	on, err := SetAllowedNetworks(data, nets, true, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\r\n  \"friendlyName\": \"x\",\r\n  // where\r\n  \"folders\": [],\r\n  \"allowedNetworks\": [\r\n    \"98:3b:67:a5:c2:a0\", // Síť\r\n    \"02:00:00:00:00:01\"\r\n  ]\r\n}\r\n"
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
	if !strings.Contains(string(off), "  // \"allowedNetworks\": [\r\n  //   \"98:3b:67:a5:c2:a0\", // Síť\r\n") {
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
	mid := []byte("{\n  // the networks\n  \"allowedNetworks\": [\"98:3b:67:a5:c2:a0\"],\n  \"folders\": []\n}\n")
	off, err = SetAllowedNetworks(mid, []Network{{"98:3b:67:a5:c2:a0", "Home"}}, false, dir)
	if err != nil || !strings.HasPrefix(string(off), "{\n  // the networks\n  // \"allowedNetworks\": [\n") || !strings.Contains(string(off), "// ],\n  \"folders\"") {
		t.Errorf("middle off:\n%s %v", off, err)
	}
	on, err = SetAllowedNetworks(off, []Network{{"98:3b:67:a5:c2:a0", "Home"}}, true, dir)
	if err != nil || !strings.HasPrefix(string(on), "{\n  // the networks\n  \"allowedNetworks\": [\n    \"98:3b:67:a5:c2:a0\" // Home\n  ],\n  \"folders\"") {
		t.Errorf("middle on:\n%s %v", on, err)
	}
	// none, empty: nothing left commented
	if none, err := SetAllowedNetworks(data, nil, false, dir); err != nil || string(none) != string(data) {
		t.Errorf("none:\n%s %v", none, err)
	}
	if empty, err := SetAllowedNetworks(data, nil, true, dir); err != nil || !strings.Contains(string(empty), "\"allowedNetworks\": []") {
		t.Errorf("empty:\n%s %v", empty, err)
	}
	// written with a capital, as by an older dms
	old := []byte("{\n  // \"AllowedNetworks\": [\n  //   \"98:3b:67:a5:c2:a0\" // Home\n  // ],\n}\n")
	if got, _, commented, err := AllowedNetworks(old); err != nil || !commented || len(got) != 1 {
		t.Errorf("commented out with a capital: %v %v %v", got, commented, err)
	}
}
