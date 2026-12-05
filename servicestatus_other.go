//go:build !windows

package main

import (
	"errors"
	"os"
)

// serviceStatus is asked of kardianos/service elsewhere: "" for it.
func serviceStatus(string) (string, error) { return "", nil }

// serviceControl is kardianos/service's elsewhere.
func serviceControl(string, string) (bool, error) { return false, nil }

// allowControl: services are root's or the user's own elsewhere.
func allowControl(string) error { return nil }

func isAccessDenied(err error) bool { return errors.Is(err, os.ErrPermission) }
