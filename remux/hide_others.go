//go:build !windows

package remux

import "os/exec"

func hideWindow(*exec.Cmd) {}
