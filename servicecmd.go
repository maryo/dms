package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kardianos/service"
	"gopkg.in/natefinch/lumberjack.v2"
)

// dms as a service, started with the computer (Windows; other inits, as
// root) or with the user's session (systemd's user services), without a
// wrapper:
//
//	dms service [-name dms] [-config file] [-start] install | uninstall | start | stop | restart | status | log [-n lines] | devices
//
// install registers dms with -config (default: config.json beside dms) as
// its arguments; on Windows it needs to run as an administrator, and lets
// the user who ran it start, stop and restart the service without
// elevation.

// errUnsupported is the error where kardianos/service knows no service
// manager (runit, s6…).
var errUnsupported = errors.New("installing as a service isn't supported here (supported: Windows, systemd, OpenRC, SysV, upstart, rc.d); start dms from the init's run script: dms -config …")

// stopServer is closed when the service is stopped: mainErr then closes
// the server, as on a signal.
var stopServer = make(chan struct{})

// asService is set by -service, which dms service install gives the
// service, or when Windows' service manager started dms (services installed
// before -service have none). A Windows service, which has no console,
// logs to dms.log beside its config file; elsewhere the log goes to the standard error, as
// services' logs do: kept by systemd's journal, by runit's or s6's logger,
// or in /var/log, rotated by logrotate (see logrotateRule).
var asService bool

// serviceLogPath is the log file of a Windows service, and of dms in the
// background (dms background).
func serviceLogPath() string {
	if !inBackground && (!asService || runtime.GOOS != "windows") {
		return ""
	}
	return "dms.log"
}

// logrotateRule is what /etc/logrotate.d/<name> gets for inits that put a
// service's output in /var/log as it is (OpenRC, SysV, rc.d): 10 MB at
// most, as a Windows service's log.
func logrotateRule(name string) string {
	return fmt.Sprintf(`# made by dms service install
/var/log/%[1]s.log /var/log/%[1]s.err {
	size 5M
	rotate 1
	missingok
	notifempty
	copytruncate
}
`, name)
}

// withLogrotate says whether the init puts the output in /var/log.
func withLogrotate(s service.System) bool {
	switch s.String() {
	case "linux-openrc", "unix-systemv", "linux-rcs":
		return true
	}
	return false
}

func serviceConfig(name, configPath string) *service.Config {
	c := &service.Config{
		Name:        name,
		DisplayName: "dms media server",
		Description: "Serves videos, music and pictures to TVs and players on the network (DLNA).",
		Arguments:   []string{"-service", "-config", configPath},
		Option:      service.KeyValue{},
	}
	if exe, err := os.Executable(); err == nil {
		c.WorkingDirectory = filepath.Dir(exe)
	}
	if sys := service.ChosenSystem(); sys != nil && strings.Contains(sys.String(), "systemd") {
		// the user's: their folders, no root (other inits have only
		// system services, installed as root)
		c.Option["UserService"] = true
	}
	return c
}

type program struct{ done chan struct{} }

func (p *program) Start(service.Service) error {
	p.done = make(chan struct{})
	go func() {
		defer close(p.done)
		if err := mainErr(); err != nil {
			slog.Error("error in main", "error", err)
			os.Exit(1)
		}
	}()
	return nil
}

func (p *program) Stop(service.Service) error {
	close(stopServer)
	<-p.done
	return nil
}

// runAsService runs dms under Windows' service manager, when started by
// it; false when not.
func runAsService() bool {
	if runtime.GOOS != "windows" || service.Interactive() {
		return false
	}
	asService = true
	s, err := service.New(&program{}, serviceConfig("dms", ""))
	if err == nil {
		err = s.Run()
	}
	if err != nil {
		slog.Error("service", "error", err)
		os.Exit(1)
	}
	return true
}

func serviceCommand(args []string, stdout io.Writer) (err error) {
	fs := flag.NewFlagSet("service", flag.ContinueOnError)
	name := fs.String("name", "dms", "the service's name")
	configPath := fs.String("config", defaultConfigPath(), "the config file the service runs with")
	start := fs.Bool("start", false, "install: start the service too")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("install | uninstall | start | stop | restart | status | log [-n lines] | devices")
	}
	abs, err := filepath.Abs(*configPath)
	if err != nil {
		return err
	}
	action := fs.Arg(0)
	switch action {
	case "devices":
		return printDevices(stdout, abs)
	case "log":
		lf := flag.NewFlagSet(action, flag.ContinueOnError)
		n := lf.Int("n", 200, "the last lines")
		if err := lf.Parse(fs.Args()[1:]); err != nil {
			return err
		}
		log, err := serviceLog(*name, abs, *n)
		if err != nil {
			return err
		}
		_, err = stdout.Write(lastLines(log, *n))
		return err
	}
	if action == "status" {
		if st, err := serviceStatus(*name); err != nil || st != "" {
			if err == nil {
				_, err = fmt.Fprintln(stdout, st)
			}
			return err
		}
	}
	if done, err := serviceControl(*name, action); done {
		return err
	}
	if service.ChosenSystem() == nil {
		if action == "status" {
			_, err := fmt.Fprintln(stdout, "unsupported")
			return err
		}
		return errUnsupported
	}
	s, err := service.New(&program{}, serviceConfig(*name, abs))
	if err != nil {
		return err
	}
	if action == "status" {
		st, err := s.Status()
		switch {
		case errors.Is(err, service.ErrNotInstalled):
			_, err = fmt.Fprintln(stdout, "not installed")
			return err
		case err != nil:
			return err
		case st == service.StatusRunning:
			_, err = fmt.Fprintln(stdout, "running")
		default:
			_, err = fmt.Fprintln(stdout, "stopped")
		}
		return err
	}
	if err := control(s, action); err != nil {
		return err
	}
	if action == "install" {
		// its installer may start and stop it without elevation
		if err := allowControl(*name); err != nil {
			return err
		}
	}
	if action == "install" && *start {
		// at once too, as a GUI's Install has it: one elevation
		defer func() {
			if err == nil {
				err = s.Start()
			}
		}()
	}
	if sys := service.ChosenSystem(); sys != nil && withLogrotate(sys) {
		rule := filepath.Join("/etc/logrotate.d", *name)
		switch action {
		case "install":
			if _, err := os.Stat(filepath.Dir(rule)); err == nil {
				return os.WriteFile(rule, []byte(logrotateRule(*name)), 0o644)
			}
		case "uninstall":
			if err := os.Remove(rule); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// logToFile writes the log to the file (only: a Windows service has no
// standard error), rotated at 5 MB, one older one kept: 10 MB at most.
func logToFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// slog's default logger writes through log's: the same lines as ever
	log.SetOutput(&lumberjack.Logger{Filename: path, MaxSize: 5, MaxBackups: 1})
	return nil
}

// control is service.Control, its error kept to tell access denied (a GUI
// then runs it elevated).
func control(s service.Service, action string) error {
	var err error
	switch action {
	case "start":
		err = s.Start()
	case "stop":
		err = s.Stop()
	case "restart":
		err = s.Restart()
	case "install":
		err = s.Install()
	case "uninstall":
		err = s.Uninstall()
	default:
		return fmt.Errorf("unknown action %s", action)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	return nil
}
