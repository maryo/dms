package main

import (
	"strings"
	"testing"
)

func TestDevicesInLog(t *testing.T) {
	log := []byte(`2026/12/05 01:39:09 INFO HTTP server address=[::]:1338
2026/12/05 01:39:09 INFO device subsystem=devices ip=192.168.1.13 type=urn:schemas-upnp-org:device:MediaRenderer:1 manufacturer="Samsung Electronics" model_name=UE55H6200 model_number=AllShare1.0 friendly_name="[TV]Samsung LED55" udn=uuid:0a21
2026/12/05 01:39:10 INFO device subsystem=devices ip=192.168.1.13 type=urn:dial-multiscreen-org:device:dialreceiver:1 manufacturer="Samsung Electronics" model_name=UE55H6200 friendly_name=x udn=uuid:other
2026/12/05 01:40:00 INFO profiles client=192.168.1.13 user_agent="SEC_HHP_[TV]Samsung LED55/1.0 DLNADOC/1.50" profiles="samsung-ue55h6200 + All TVs" model_name=UE55H6200
2026/12/05 02:00:00 INFO device subsystem=devices ip=192.168.1.14 type=urn:schemas-upnp-org:device:MediaRenderer:1 manufacturer="Samsung Electronics" model_name=UE55H6200 model_number=AllShare1.0 friendly_name="[TV]Samsung LED55" udn=uuid:0a21
not a log line
`)
	d := devicesInLog(log)
	if len(d) != 1 {
		t.Fatalf("%+v", d)
	}
	if d[0].Address != "192.168.1.14" || d[0].Name != "[TV]Samsung LED55" || d[0].ModelNumber != "AllShare1.0" || d[0].Seen != "2026/12/05 02:00:00" || d[0].Profiles != "" {
		t.Errorf("the latest, at its new address (no profiles logged there yet): %+v", d[0])
	}
	if got := string(lastLines(log, 2)); !strings.HasPrefix(got, "2026/12/05 02:00:00") || !strings.HasSuffix(got, "not a log line\n") {
		t.Errorf("last lines: %q", got)
	}
	_, msg, attrs, ok := parseLogLine(`2026/12/05 01:40:00 INFO profiles client=1.2.3.4 user_agent="a \"b\" c" profiles="x + y"`)
	if !ok || msg != "profiles" || attrs["user_agent"] != `a "b" c` || attrs["profiles"] != "x + y" || attrs["client"] != "1.2.3.4" {
		t.Errorf("%q %v %v", msg, attrs, ok)
	}
}
