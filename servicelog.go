package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/kardianos/service"

	"github.com/anacrolix/dms/dlna/dms"
)

// For a settings GUI: dms service log prints the last lines of the
// service's log, wherever it is kept, dms service devices the devices it
// saw.

// serviceLog is the service's log, all of it that is kept (the journal: its
// last maxLines).
func serviceLog(name, configPath string, maxLines int) ([]byte, error) {
	switch sys := service.ChosenSystem(); {
	case runtime.GOOS == "windows":
		b, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "dms.log"))
		if os.IsNotExist(err) {
			return nil, nil // nothing logged yet
		}
		return b, err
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

// knownDevicesPath is the file of the devices dms saw: devices.json beside
// the config file, else in dms's folder in the user's config folder; ""
// for none.
func knownDevicesPath(configPath string) string {
	if configPath != "" {
		return filepath.Join(filepath.Dir(configPath), "devices.json")
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "dms", "devices.json")
	}
	return ""
}

func printDevices(stdout io.Writer, configPath string) error {
	devices, err := dms.ReadKnownDevices(knownDevicesPath(configPath))
	if err != nil {
		return err
	}
	if devices == nil {
		devices = []dms.KnownDevice{}
	}
	dms.SortKnownDevices(devices)
	out, err := json.MarshalIndent(devices, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(out))
	return err
}
