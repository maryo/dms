package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// serviceStatus is the Windows service's state asked with only the right
// to read it: kardianos/service asks the service manager for all rights,
// which a user who isn't an administrator (a GUI) is refused.
func serviceStatus(name string) (string, error) {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return "", err
	}
	defer windows.CloseServiceHandle(m)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	s, err := windows.OpenService(m, n, windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return "not installed", nil
	}
	if err != nil {
		return "", err
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(s, &st); err != nil {
		return "", err
	}
	if st.CurrentState == windows.SERVICE_RUNNING {
		return "running", nil
	}
	return "stopped", nil
}
