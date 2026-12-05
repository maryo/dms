package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// dms background: dms running without a service, until stopped or the
// computer restarts, for a settings GUI on a computer without dms as a
// service (or where services aren't supported).
//
//	dms background [-config file] start | stop | restart | status
//
// The process logs to dms.log beside the config file (10 MB at most) and
// keeps its process ID in dms.pid there, removed when it stops. A dms.pid
// of no running dms (the computer restarted, the ID is another program's)
// is as none.

// inBackground is set by -background, which dms background start gives
// the process it starts.
var inBackground bool

func itoa(i int) string { return strconv.Itoa(i) }

func pidPath(configPath string) string { return filepath.Join(filepath.Dir(configPath), "dms.pid") }

// backgroundPID is the process ID of dms running in the background with
// the config; false when none runs.
func backgroundPID(configPath string) (int, bool) {
	b, err := os.ReadFile(pidPath(configPath))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, isDms(pid)
}

// writePID notes the running process in dms.pid; removePID removes it, if
// it is this process's.
func writePID(configPath string) error {
	return os.WriteFile(pidPath(configPath), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
}

func removePID(configPath string) {
	if b, err := os.ReadFile(pidPath(configPath)); err == nil && strings.TrimSpace(string(b)) == strconv.Itoa(os.Getpid()) {
		os.Remove(pidPath(configPath))
	}
}

func backgroundCommand(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("background", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath(), "the config file dms runs with")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("start | stop | restart | status")
	}
	abs, err := filepath.Abs(*configPath)
	if err != nil {
		return err
	}
	switch fs.Arg(0) {
	case "status":
		status := "stopped"
		if _, ok := backgroundPID(abs); ok {
			status = "running"
		}
		_, err := fmt.Fprintln(stdout, status)
		return err
	case "start":
		return startBackground(abs)
	case "stop":
		return stopBackground(abs)
	case "restart":
		if err := stopBackground(abs); err != nil {
			return err
		}
		return startBackground(abs)
	}
	return fmt.Errorf("%s: start | stop | restart | status", fs.Arg(0))
}

func startBackground(configPath string) error {
	if _, ok := backgroundPID(configPath); ok {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "-background", "-config", configPath)
	cmd.Dir = filepath.Dir(configPath)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	// running once it has noted its ID; stopped at once (the port taken,
	// the config wrong): its log says why
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		select {
		case <-exited:
			return fmt.Errorf("dms stopped at once; see %s", filepath.Join(filepath.Dir(configPath), "dms.log"))
		case <-time.After(100 * time.Millisecond):
		}
		if pid, ok := backgroundPID(configPath); ok && pid == cmd.Process.Pid {
			// the log says it, if the server can't start after all
			select {
			case <-exited:
				return fmt.Errorf("dms stopped at once; see %s", filepath.Join(filepath.Dir(configPath), "dms.log"))
			case <-time.After(time.Second):
			}
			return nil
		}
	}
	return errors.New("dms didn't start in 10 seconds")
}

func stopBackground(configPath string) error {
	pid, ok := backgroundPID(configPath)
	if !ok {
		return nil
	}
	if err := askToStop(pid); err != nil {
		return err
	}
	// it saves what it keeps (caches, devices) and exits
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if !isDms(pid) {
			return nil
		}
	}
	return kill(pid)
}
