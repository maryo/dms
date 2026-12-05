package main

import (
	"bytes"
	"encoding/json"
	"errors"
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
// last maxLines); with dms in the background or without the service
// installed, dms background's.
func serviceLog(name, configPath string, maxLines int) ([]byte, error) {
	sys := service.ChosenSystem()
	_, background := backgroundPID(configPath)
	if runtime.GOOS == "windows" || sys == nil || background || !serviceInstalled(name, configPath) {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), "dms.log"))
		if os.IsNotExist(err) {
			return nil, nil // nothing logged yet
		}
		return b, err
	}
	switch {
	case strings.Contains(sys.String(), "systemd"):
		return exec.Command("journalctl", "--user", "-u", name, "-o", "cat", "--no-pager",
			"-n", strconv.Itoa(maxLines)).Output()
	case withLogrotate(sys):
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

// serviceInstalled says whether the service is installed (as far as can be
// told: yes, when it can't).
func serviceInstalled(name, configPath string) bool {
	s, err := service.New(&program{}, serviceConfig(name, configPath))
	if err != nil {
		return true
	}
	_, err = s.Status()
	return !errors.Is(err, service.ErrNotInstalled)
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
