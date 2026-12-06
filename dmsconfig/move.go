package dmsconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// MoveConfig puts the config file at from to to, with the data dms keeps
// beside it (its known devices and bookmarks, where the config's paths
// put them elsewhere then; not the cache, made again): copied, a file
// already at a place renamed aside (.old). retire: from renamed aside too
// after (else it stays). Without a file at from, nothing.
func MoveConfig(from, to string, retire bool) error {
	data, err := os.ReadFile(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var c Config
	if _, err := Parse(data, &c); err != nil {
		return err
	}
	if samePath(from, to) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := setAside(to); err != nil {
		return err
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		return err
	}
	old, now := c.Locate(from), c.Locate(to)
	for _, f := range [][2]string{{old.Devices, now.Devices}, {old.Bookmarks, now.Bookmarks}} {
		if f[0] == "" || f[1] == "" || samePath(f[0], f[1]) {
			continue
		}
		b, err := os.ReadFile(f[0])
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(f[1]), 0o755); err != nil {
			return err
		}
		if err := setAside(f[1]); err != nil {
			return err
		}
		if err := os.WriteFile(f[1], b, 0o644); err != nil {
			return err
		}
	}
	if retire {
		return setAside(from)
	}
	return nil
}

// setAside renames the file, if there, to a free name: name.old, else
// name.old2, ….
func setAside(name string) error {
	if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for i := 1; ; i++ {
		aside := name + ".old"
		if i > 1 {
			aside += fmt.Sprint(i)
		}
		if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
			return os.Rename(name, aside)
		}
	}
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
