package remux

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps ffmpeg from opening a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
