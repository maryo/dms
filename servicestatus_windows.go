package main

import (
	"errors"
	"time"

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

// serviceControl starts, stops or restarts the Windows service asking only
// for those rights (kardianos/service asks for all, which only an
// administrator gets), so that the user dms service install gave them to
// can without elevation; done is false for other actions.
func serviceControl(name, action string) (done bool, err error) {
	if action != "start" && action != "stop" && action != "restart" {
		return false, nil
	}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return true, err
	}
	defer windows.CloseServiceHandle(m)
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return true, err
	}
	s, err := windows.OpenService(m, n, windows.SERVICE_START|windows.SERVICE_STOP|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return true, err
	}
	defer windows.CloseServiceHandle(s)
	if action == "stop" || action == "restart" {
		var st windows.SERVICE_STATUS
		if err := windows.ControlService(s, windows.SERVICE_CONTROL_STOP, &st); err != nil &&
			!errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return true, err
		}
		if err := waitForState(s, windows.SERVICE_STOPPED); err != nil {
			return true, err
		}
	}
	if action == "start" || action == "restart" {
		if err := windows.StartService(s, 0, nil); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return true, err
		}
		return true, waitForState(s, windows.SERVICE_RUNNING)
	}
	return true, nil
}

func waitForState(s windows.Handle, state uint32) error {
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var st windows.SERVICE_STATUS
		if err := windows.QueryServiceStatus(s, &st); err != nil {
			return err
		}
		if st.CurrentState == state {
			return nil
		}
	}
	return errors.New("the service didn't change its state in 30 seconds")
}

// allowControl lets the user running dms service install (the one who
// elevated: on a computer of one user, that user) start, stop and restart
// the service without elevation, as a GUI does.
func allowControl(name string) error {
	t := windows.GetCurrentProcessToken()
	u, err := t.GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	access := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.SERVICE_START | windows.SERVICE_STOP | windows.SERVICE_QUERY_STATUS |
			windows.SERVICE_QUERY_CONFIG | windows.SERVICE_INTERROGATE | windows.READ_CONTROL,
		AccessMode:  windows.GRANT_ACCESS,
		Inheritance: windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(u.User.Sid),
		},
	}}
	newDACL, err := windows.ACLFromEntries(access, dacl)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(name, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, newDACL, nil)
}

func isAccessDenied(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) }
