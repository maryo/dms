package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/kardianos/service"
)

// The service's log, wherever it is kept, for a settings GUI: dms service
// log prints its last lines, dms service devices the devices it saw.

// serviceLog is the service's log, all of it that is kept (the journal: its
// last maxLines).
func serviceLog(name, configPath string, maxLines int) ([]byte, error) {
	switch sys := service.ChosenSystem(); {
	case runtime.GOOS == "windows":
		return os.ReadFile(filepath.Join(filepath.Dir(configPath), "dms.log"))
	case sys != nil && strings.Contains(sys.String(), "systemd"):
		return exec.Command("journalctl", "--user", "-u", name, "-o", "cat", "--no-pager",
			"-n", strconv.Itoa(maxLines)).Output()
	case sys != nil && withLogrotate(sys):
		// the output, the log on the standard error (as root: the files are
		// root's)
		var all []byte
		for _, f := range []string{"/var/log/" + name + ".err", "/var/log/" + name + ".log"} {
			b, err := os.ReadFile(f)
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			all = append(all, b...)
		}
		return all, nil
	}
	return nil, errUnsupported
}

// lastLines are the last n lines of the log.
func lastLines(log []byte, n int) []byte {
	lines := bytes.SplitAfter(log, []byte("\n"))
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return bytes.Join(lines, nil)
}

// seenDevice is a renderer the log says the service saw.
type seenDevice struct {
	UDN          string `json:"udn"`
	Name         string `json:"name"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	ModelNumber  string `json:"modelNumber,omitempty"`
	Address      string `json:"address"`
	// The profiles applied to it, in their order, as last logged.
	Profiles string `json:"profiles,omitempty"`
	// When it was last seen: the log line's time.
	Seen string `json:"seen"`
}

// devicesInLog are the renderers the log's "device" lines tell of, the
// latest of each, with the profiles its "profiles" lines (by address) say
// it got; by name.
func devicesInLog(log []byte) []seenDevice {
	byUDN := map[string]*seenDevice{}
	profiles := map[string]string{} // by address
	sc := bufio.NewScanner(bytes.NewReader(log))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		when, msg, attrs, ok := parseLogLine(line)
		if !ok {
			continue
		}
		switch msg {
		case "device":
			if !strings.Contains(attrs["type"], ":MediaRenderer:") || attrs["udn"] == "" {
				continue
			}
			byUDN[attrs["udn"]] = &seenDevice{
				UDN: attrs["udn"], Name: attrs["friendly_name"], Manufacturer: attrs["manufacturer"],
				Model: attrs["model_name"], ModelNumber: attrs["model_number"], Address: attrs["ip"], Seen: when,
			}
		case "profiles":
			profiles[attrs["client"]] = attrs["profiles"]
		}
	}
	var ret []seenDevice
	for _, d := range byUDN {
		d.Profiles = profiles[d.Address]
		ret = append(ret, *d)
	}
	sort.Slice(ret, func(i, j int) bool { return ret[i].Name < ret[j].Name })
	return ret
}

// parseLogLine reads a line as dms logs: "2026/12/05 01:39:09 INFO msg
// key=value key="quoted value"…": its time, message and attributes.
func parseLogLine(line string) (when, msg string, attrs map[string]string, ok bool) {
	f := strings.SplitN(line, " ", 4)
	if len(f) < 4 || f[2] != "INFO" && f[2] != "WARN" && f[2] != "ERROR" && f[2] != "DEBUG" {
		return "", "", nil, false
	}
	when, rest := f[0]+" "+f[1], f[3]
	msg, rest, _ = strings.Cut(rest, " ")
	attrs = map[string]string{}
	for rest != "" {
		key, after, found := strings.Cut(rest, "=")
		if !found {
			break
		}
		var value string
		if strings.HasPrefix(after, `"`) {
			q, err := strconv.QuotedPrefix(after)
			if err != nil {
				break
			}
			value, _ = strconv.Unquote(q)
			after = after[len(q):]
		} else {
			value, after, _ = strings.Cut(after, " ")
			after = " " + after
		}
		attrs[key] = value
		rest = strings.TrimPrefix(after, " ")
	}
	return when, msg, attrs, true
}

func printDevices(stdout io.Writer, log []byte) error {
	devices := devicesInLog(log)
	if devices == nil {
		devices = []seenDevice{}
	}
	out, err := json.MarshalIndent(devices, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(out))
	return err
}
