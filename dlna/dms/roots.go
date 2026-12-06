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

// Root is a folder served as a top level folder under a name of its own.
type Root struct {
	// The name; empty for the folder's own name.
	Label string
	Path  string
}

// rootsFS serves several folders side by side, each as a top level folder
// under its name.
type rootsFS struct {
	names []string          // in the order given
	dirs  map[string]string // name → folder
}

func newRootsFS(roots []Root) (*rootsFS, error) {
	r := &rootsFS{dirs: make(map[string]string)}
	for _, root := range roots {
		dir := filepath.Clean(root.Path)
		name := root.Label
		if name == "" {
			name = filepath.Base(dir)
		}
		if name == "." || name == ".." || strings.ContainsAny(name, `/\:`) {
			return nil, fmt.Errorf("unusable name %q for %q", name, root.Path)
		}
		if _, ok := r.dirs[name]; ok {
			return nil, fmt.Errorf("two folders named %q", name)
		}
		r.names = append(r.names, name)
		r.dirs[name] = dir
	}
	return r, nil
}

// split returns the folder of the path's top level name, and the rest of the
// path in it.
func (r *rootsFS) split(name string) (dir, rest string, err error) {
	if !fs.ValidPath(name) {
		return "", "", fs.ErrInvalid
	}
	top, rest, _ := strings.Cut(name, "/")
	dir, ok := r.dirs[top]
	if !ok {
		return "", "", fs.ErrNotExist
	}
	if rest == "" {
		rest = "."
	}
	return dir, rest, nil
}

// realPath returns the path on the real filesystem for a path in r.
func (r *rootsFS) realPath(name string) (string, error) {
	dir, rest, err := r.split(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(rest)), nil
}

func (r *rootsFS) Open(name string) (fs.File, error) {
	if name == "." {
		return &rootsDir{r: r}, nil
	}
	dir, rest, err := r.split(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	f, err := os.DirFS(dir).Open(rest)
	if err != nil || rest != "." {
		return f, err
	}
	return namedDir{f, name}, nil
}

// namedDir is a top level folder, which has its name in r rather than its
// own.
type namedDir struct {
	fs.File
	name string
}

func (d namedDir) Stat() (fs.FileInfo, error) {
	fi, err := d.File.Stat()
	if err != nil {
		return nil, err
	}
	return namedInfo{fi, d.name}, nil
}

func (d namedDir) ReadDir(n int) ([]fs.DirEntry, error) {
	return d.File.(fs.ReadDirFile).ReadDir(n)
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
	r       *rootsFS
	entries []fs.DirEntry
	read    bool
}

func (d *rootsDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if !d.read {
		d.read = true
		for _, name := range d.r.names {
			if fi, err := fs.Stat(d.r, name); err == nil {
				d.entries = append(d.entries, fs.FileInfoToDirEntry(fi))
			}
		}
	}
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
