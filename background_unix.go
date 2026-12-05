//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// detach makes the process outlive whoever started it: its own session,
// no terminal.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// isDms says whether the process runs (on Linux: this program).
func isDms(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	if runtime.GOOS != "linux" {
		return true
	}
	exe, err := os.Readlink("/proc/" + itoa(pid) + "/exe")
	if err != nil {
		return false
	}
	self, err := os.Executable()
	if err != nil {
		return true
	}
	// replaced by a newer dms while it runs: "… (deleted)"
	exe = strings.TrimSuffix(exe, " (deleted)")
	if s, err := filepath.EvalSymlinks(self); err == nil {
		self = s
	}
	return exe == self
}

// waitForStop is a background process's: SIGTERM stops it, as it does dms
// anywhere.
func waitForStop() {}

func askToStop(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }

func kill(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }
