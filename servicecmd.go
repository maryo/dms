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

	"github.com/kardianos/service"
)

// dms as a service, started with the computer (Windows) or with the user's
// session (systemd's user services on Linux; others as kardianos/service
// knows them), without a wrapper:
//
//	dms service [-name dms] [-config file] install | uninstall | start | stop | restart | status
//
// install registers dms with -config (default: config.json beside dms) as
// its arguments; on Windows it needs to run as an administrator.

// stopServer is closed when the service is stopped: mainErr then closes
// the server, as on a signal.
var stopServer = make(chan struct{})

// serviceLogPath is the log file of a Windows service, which has no
// console: dms.log beside the config file, unless LogPath says otherwise.
var serviceLogPath string

func serviceConfig(name, configPath string) *service.Config {
	c := &service.Config{
		Name:        name,
		DisplayName: "dms media server",
		Description: "Serves videos, music and pictures to TVs and players on the network (DLNA).",
		Arguments:   []string{"-config", configPath},
		Option:      service.KeyValue{},
	}
	if exe, err := os.Executable(); err == nil {
		c.WorkingDirectory = filepath.Dir(exe)
	}
	if runtime.GOOS != "windows" {
		c.Option["UserService"] = true // the user's: their folders, no root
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
	serviceLogPath = "dms.log"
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

func serviceCommand(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("service", flag.ContinueOnError)
	name := fs.String("name", "dms", "the service's name")
	configPath := fs.String("config", defaultConfigPath(), "the config file the service runs with")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("install | uninstall | start | stop | restart | status")
	}
	abs, err := filepath.Abs(*configPath)
	if err != nil {
		return err
	}
	s, err := service.New(&program{}, serviceConfig(*name, abs))
	if err != nil {
		return err
	}
	action := fs.Arg(0)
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
	return service.Control(s, action)
}

// logToFile writes the log to the file as well as to the standard error.
func logToFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	// slog's default logger writes through log's: the same lines as ever
	log.SetOutput(fileAndStderr{f})
	return nil
}

// fileAndStderr writes to the file, then to the standard error, which a
// Windows service hasn't: its errors are left out.
type fileAndStderr struct{ f *os.File }

func (w fileAndStderr) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	os.Stderr.Write(p)
	return n, err
}
