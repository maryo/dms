//go:build !windows

package main

// serviceStatus is asked of kardianos/service elsewhere: "" for it.
func serviceStatus(string) (string, error) { return "", nil }
