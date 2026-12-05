package dmsconfig

import "testing"

func TestServes(t *testing.T) {
	home := map[string]string{"98:3B:67:A5:C2:A0": "Home"}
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
		{"empty list: none", Config{AllowedNetworks: map[string]string{}}, "98:3b:67:a5:c2:a0", false},
		{"any still", Config{AllowedNetworks: home, ServeOnAnyNetwork: true}, "02:00:00:00:00:01", true},
	} {
		if got := c.c.Serves(c.router); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
