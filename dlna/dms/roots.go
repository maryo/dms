package dms

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// rootsFS serves several folders side by side, each as a top level folder
// under its name. It maps the names to the folders.
type rootsFS map[string]string

// newRootsFS takes the folders and their names, an empty name for the
// folder's own.
func newRootsFS(folders map[string]string) (rootsFS, error) {
	r := make(rootsFS)
	for dir, name := range folders {
		dir = filepath.Clean(dir)
		if name == "" {
			name = filepath.Base(dir)
		}
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "/") || strings.ContainsRune(name, filepath.Separator) {
			return nil, fmt.Errorf("no name for %q", dir)
		}
		if other, ok := r[name]; ok {
			return nil, fmt.Errorf("%q and %q have the same name", other, dir)
		}
		r[name] = dir
	}
	return r, nil
}

// split returns the folder of the path's top level folder, and the rest of
// the path in it.
func (r rootsFS) split(name string) (dir, rest string, err error) {
	if !fs.ValidPath(name) {
		return "", "", fs.ErrInvalid
	}
	top, rest, _ := strings.Cut(name, "/")
	dir, ok := r[top]
	if !ok {
		return "", "", fs.ErrNotExist
	}
	if rest == "" {
		rest = "."
	}
	return dir, rest, nil
}

// realPath returns the path on the real filesystem for a path in r.
func (r rootsFS) realPath(name string) (string, error) {
	dir, rest, err := r.split(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(rest)), nil
}

func (r rootsFS) Open(name string) (fs.File, error) {
	if name == "." {
		d := &rootsDir{}
		for name := range r {
			if fi, err := fs.Stat(r, name); err == nil {
				d.entries = append(d.entries, fs.FileInfoToDirEntry(fi))
			}
		}
		return d, nil
	}
	dir, rest, err := r.split(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	f, err := os.DirFS(dir).Open(rest)
	if err != nil {
		// The error names the path in r, not in the folder.
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			pathErr.Path = name
		}
		return nil, err
	}
	if rest != "." {
		return f, nil
	}
	return namedDir{f.(fs.ReadDirFile), name}, nil
}

// namedDir is a top level folder, which has its name in r rather than its
// own.
type namedDir struct {
	fs.ReadDirFile
	name string
}

func (d namedDir) Stat() (fs.FileInfo, error) {
	fi, err := d.ReadDirFile.Stat()
	if err != nil {
		return nil, err
	}
	return namedInfo{fi, d.name}, nil
}

type namedInfo struct {
	fs.FileInfo
	name string
}

func (i namedInfo) Name() string {
	return i.name
}

// rootsDir is the top level. It isn't a folder on the disk, so it
// implements what fs.FS needs of a directory itself.
type rootsDir struct {
	entries []fs.DirEntry
}

func (d *rootsDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		ret := d.entries
		d.entries = nil
		return ret, nil
	}
	if len(d.entries) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(d.entries))
	ret := d.entries[:n]
	d.entries = d.entries[n:]
	return ret, nil
}

func (d *rootsDir) Stat() (fs.FileInfo, error) {
	return rootsInfo{}, nil
}

func (d *rootsDir) Close() error {
	return nil
}

func (d *rootsDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: ".", Err: errors.New("is a directory")}
}

type rootsInfo struct{}

func (rootsInfo) Name() string {
	return "."
}

func (rootsInfo) Size() int64 {
	return 0
}

func (rootsInfo) Mode() fs.FileMode {
	return fs.ModeDir | 0o555
}

func (rootsInfo) ModTime() time.Time {
	return time.Time{}
}

func (rootsInfo) IsDir() bool {
	return true
}

func (rootsInfo) Sys() any {
	return nil
}
