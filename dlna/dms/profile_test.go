package dms

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

var now = time.Now

func writeProfiles(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestProfileFor(t *testing.T) {
	dir := writeProfiles(t, map[string]string{
		"samsung.json":   `{"UserAgent": "SEC_HHP_", "Manufacturer": "(?i)^samsung", "MaxTracks": 1}`,
		"samsung-h.json": `{"ModelName": "^UE\\d\\dH\\d{4}$", "MaxTracks": 2}`,
		"ue55h.json":     `{"ModelName": "^UE55H", "MaxTracks": 3}`,
		"ue40f.json":     `{"ModelName": "^UE40F", "Priority": 1, "MaxTracks": 4}`,
		"f-series.json":  `{"ModelName": "^UE\\d\\dF", "MaxTracks": 5}`,
	})
	ps, err := LoadProfiles(dir, json.RawMessage(`{
		"Bedroom": {"Uuid": "uuid:0AF0", "PreferredSubtitleLanguages": ["a"]},
		"Kids": {"Ip": "10.0.0.9", "PreferredSubtitleLanguages": ["b"]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	s := &Server{Profiles: ps, renderers: newRenderers(testLogger()), Logger: slog.New(slog.NewTextHandler(&logged, nil))}
	s.renderers.byIP["192.168.1.13"] = map[string]*deviceEntry{
		"http://192.168.1.13:7676/smp_15_": {desc: DeviceDescription{Manufacturer: "Samsung Electronics", ModelName: "UE55H6200"}, fetched: now(), seen: now()},
	}
	s.renderers.byIP["192.168.1.15"] = map[string]*deviceEntry{
		"http://192.168.1.15:7676/smp_15_": {desc: DeviceDescription{Manufacturer: "Samsung Electronics", ModelName: "UE40F6400", UDN: "uuid:0af0"}, fetched: now(), seen: now()},
	}
	for _, ip := range []string{"192.168.1.14", "10.0.0.9"} {
		s.renderers.searched[ip] = now() // no searching
	}
	req := func(ip, ua string) *Profile {
		r := httptest.NewRequest("POST", "/ctl", nil)
		r.RemoteAddr = ip + ":40000"
		r.Header.Set("User-Agent", ua)
		return s.profileFor(r)
	}
	for _, c := range []struct{ ip, ua, want string }{
		{"192.168.1.13", "SEC_HHP_[TV]Samsung LED55/1.0", "samsung-h"}, // by model over by User-Agent; samsung-h, ue55h alike: the first
		{"192.168.1.13", "VLC", "samsung-h"},                           // by the description alone
		{"192.168.1.14", "SEC_HHP_[TV]Samsung LED55/1.0", "samsung"},   // description unknown: by the User-Agent
		{"192.168.1.14", "VLC", ""},
		{"192.168.1.15", "VLC", "ue40f + Bedroom"}, // of a higher Priority; its own by its UUID over it
		{"10.0.0.9", "VLC", "Kids"},                // its own, by its address
	} {
		if got := req(c.ip, c.ua).Name; got != c.want {
			t.Errorf("%s %s: %q, want %q", c.ip, c.ua, got, c.want)
		}
	}
	if !strings.Contains(logged.String(), `profiles="samsung-h, ue55h"`) {
		t.Errorf("the tie not logged:\n%s", logged.String())
	}
	if strings.Contains(logged.String(), "f-series") {
		t.Errorf("a tie logged where Priority decided:\n%s", logged.String())
	}
	if p := s.profileByName("ue40f + Bedroom"); p.PreferredSubtitleLanguages[0] != "a" || p.MaxTracks != 4 {
		t.Errorf("by name: %+v", p)
	}
	if p := s.profileByName("gone"); p != ps.Default {
		t.Errorf("unknown: %+v", p)
	}
}
