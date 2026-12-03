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

// rootsFS serves folders side by side: its top level lists them under their
// labels, and "label/rest" is "rest" in the folder.
type rootsFS struct {
	labels []string // in the order given
	roots  map[string]Root
	fss    map[string]fs.FS
}

func newRootsFS(roots []Root) (*rootsFS, error) {
	r := &rootsFS{roots: make(map[string]Root), fss: make(map[string]fs.FS)}
	for _, root := range roots {
		label := root.Label
		if label == "" {
			label = filepath.Base(filepath.Clean(root.Path))
		}
		if label == "" || label == "." || label == ".." || strings.ContainsAny(label, `/\`) {
			return nil, fmt.Errorf("unusable name %q for %q", label, root.Path)
		}
		if _, dup := r.roots[label]; dup {
			return nil, fmt.Errorf("two folders named %q", label)
		}
		r.labels = append(r.labels, label)
		r.roots[label] = Root{Label: label, Path: root.Path}
		r.fss[label] = os.DirFS(root.Path)
	}
	return r, nil
}

// split is the label and the path within its folder.
func (r *rootsFS) split(name string) (label, rest string, err error) {
	if !fs.ValidPath(name) {
		return "", "", fs.ErrInvalid
	}
	label, rest, _ = strings.Cut(name, "/")
	if rest == "" {
		rest = "."
	}
	if _, ok := r.fss[label]; !ok {
		return "", "", fs.ErrNotExist
	}
	return label, rest, nil
}

// realPath is the path on the real filesystem of a path in r.
func (r *rootsFS) realPath(name string) (string, error) {
	label, rest, err := r.split(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(r.roots[label].Path, filepath.FromSlash(rest)), nil
}

func (r *rootsFS) Open(name string) (fs.File, error) {
	if name == "." {
		return &rootsDir{fs: r}, nil
	}
	label, rest, err := r.split(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	f, err := r.fss[label].Open(rest)
	if err != nil || rest != "." {
		return f, err
	}
	return labeledDir{f, label}, nil
}

// labeledDir is a folder's top, named by its label.
type labeledDir struct {
	fs.File
	label string
}

func (d labeledDir) Stat() (fs.FileInfo, error) {
	fi, err := d.File.Stat()
	if err != nil {
		return nil, err
	}
	return labeledInfo{fi, d.label}, nil
}

func (d labeledDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if rd, ok := d.File.(fs.ReadDirFile); ok {
		return rd.ReadDir(n)
	}
	return nil, errors.New("not a directory")
}

type labeledInfo struct {
	fs.FileInfo
	label string
}

func (i labeledInfo) Name() string { return i.label }

// rootsDir is the top level: a folder of the folders.
type rootsDir struct {
	fs   *rootsFS
	read int
}

func (d *rootsDir) Stat() (fs.FileInfo, error) { return rootsInfo{}, nil }
func (d *rootsDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: ".", Err: errors.New("is a directory")}
}
func (d *rootsDir) Close() error { return nil }

func (d *rootsDir) ReadDir(n int) ([]fs.DirEntry, error) {
	var ret []fs.DirEntry
	for d.read < len(d.fs.labels) && (n <= 0 || len(ret) < n) {
		label := d.fs.labels[d.read]
		d.read++
		fi, err := fs.Stat(d.fs, label)
		if err != nil {
			continue // a folder that is gone isn't listed
		}
		ret = append(ret, fs.FileInfoToDirEntry(fi))
	}
	if n > 0 && len(ret) == 0 {
		return nil, io.EOF
	}
	return ret, nil
}

type rootsInfo struct{}

func (rootsInfo) Name() string       { return "." }
func (rootsInfo) Size() int64        { return 0 }
func (rootsInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (rootsInfo) ModTime() time.Time { return time.Time{} }
func (rootsInfo) IsDir() bool        { return true }
func (rootsInfo) Sys() any           { return nil }
