package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// detach makes the process outlive whoever started it, without a console.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

// isDms says whether the process runs this program.
func isDms(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil || code != 259 { // STILL_ACTIVE
		return false
	}
	buf := make([]uint16, windows.MAX_PATH*2)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return false
	}
	self, err := os.Executable()
	if err != nil {
		return true
	}
	return strings.EqualFold(filepath.Clean(windows.UTF16ToString(buf[:n])), filepath.Clean(self))
}

// A background process has no console to be told to stop by: it waits on
// an event of its process ID.
func stopEventName(pid int) string { return `Local\dms-stop-` + itoa(pid) }

// waitForStop stops the server when the event is set (dms background
// stop).
func waitForStop() {
	name, _ := windows.UTF16PtrFromString(stopEventName(os.Getpid()))
	ev, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil {
		return
	}
	go func() {
		windows.WaitForSingleObject(ev, windows.INFINITE)
		close(stopServer)
	}()
}

func askToStop(pid int) error {
	name, _ := windows.UTF16PtrFromString(stopEventName(pid))
	ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return kill(pid) // started by a dms before events
	}
	defer windows.CloseHandle(ev)
	return windows.SetEvent(ev)
}

func kill(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}
