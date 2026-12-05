//go:build !linux && !windows

package netid

import "errors"

func current() ([]Network, error) { return nil, errors.New("not supported here") }
